package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/hostpower"
	"ur-backupos/internal/state"
	"ur-backupos/internal/strictjson"
)

func powerFixture(t *testing.T) (*browserFixture, string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return browserFixtureWithConfig(t, false, false, func(c *Config) { c.PowerSpoolDir = dir }), dir
}

func waitFor(t *testing.T, what string, done func() bool) {
	t.Helper()
	for until := time.Now().Add(20 * time.Second); !done(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(until) {
			t.Fatal("waited for ", what)
		}
	}
}

func TestPowerFinishesJobsFirstAndCanBeCancelled(t *testing.T) {
	f, dir := powerFixture(t)
	ctx := context.Background()
	store := f.server.state
	request := filepath.Join(dir, "request.json")
	admin := catalogBrowserLogin(t, f, "admin")
	post := func(path, id string) (int, string) {
		v := url.Values{"csrf": {admin.csrf}}
		if id != "" {
			v.Set("id", id)
		}
		return catalogBrowserCall(t, f, admin, "POST", "/admin/system/power/"+path, v)
	}
	page := func(path string) string {
		_, body := catalogBrowserCall(t, f, admin, "GET", path, nil)
		return body
	}
	claim, err := store.ClaimNext(ctx, time.Now().UTC(), 8, 10*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if code, _ := post("ask", "halt"); code != 400 {
		t.Fatal("unknown action", code)
	}
	if code, _ := post("cancel", ""); code != 409 {
		t.Fatal("cancelled nothing", code)
	}
	if code, body := post("ask", "off"); code != 200 || !strings.Contains(body, "Power off the appliance?") || !strings.Contains(body, "Jobs are still running") || !strings.Contains(body, "/admin/jobs/detail?id="+claim.ID) {
		t.Fatal(code, body)
	}
	if store.IntakeHeld() {
		t.Fatal("the question alone stopped jobs")
	}
	if code, body := post("start", "restart"); code != 200 || !strings.Contains(body, "Restart requested") {
		t.Fatal(code, body)
	}
	if code, _ := post("start", "off"); code != 409 {
		t.Fatal("second request", code)
	}
	if _, err := store.ClaimNext(ctx, time.Now().UTC(), 8, time.Minute); !errors.Is(err, state.ErrNoJob) {
		t.Fatal("new job before the restart", err)
	}
	time.Sleep(1500 * time.Millisecond)
	if _, err := os.Stat(request); err == nil {
		t.Fatal("request next to a running job")
	}
	if code, body := post("cancel", ""); code != 200 || !strings.Contains(body, "New jobs start again") || store.IntakeHeld() {
		t.Fatal(code, body)
	}

	if code, _ := post("start", "restart"); code != 200 {
		t.Fatal(code)
	}
	now := time.Now().UTC()
	if err := store.Resolve(ctx, claim, now, state.Outcome{JobID: claim.ID, ExecutionID: claim.ExecutionID, Status: state.Committed, Reference: strings.Repeat("a", 64), Quiescent: true}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the request", func() bool { _, err := os.Stat(request); return err == nil })
	var sent hostpower.Request
	raw, err := os.ReadFile(request)
	if err != nil || strictjson.Decode(raw, &sent) != nil || sent.Action != hostpower.Restart || sent.Actor != "bootstrap-admin" || sent.Check(f.server.browser.power.bootID, time.Now()) != nil {
		t.Fatal(string(raw), err)
	}
	waitFor(t, "the page", func() bool { return strings.Contains(page("/admin/system/power"), "The appliance is restarting") })
	if code, _ := post("cancel", ""); code != 409 {
		t.Fatal("cancelled too late", code)
	}
	writePowerStatus(t, dir, hostpower.Status{Action: sent.Action, Actor: sent.Actor, State: hostpower.Failed, BootID: sent.BootID, At: time.Now().UTC(), Error: hostpower.BusyError})
	waitFor(t, "the refusal", func() bool {
		return strings.Contains(page("/admin/system/power"), "Another system task is still running")
	})
	if store.IntakeHeld() {
		t.Fatal("jobs stay stopped after a refusal")
	}
	audit := page("/admin/audit")
	for _, want := range []string{"Restart or power off: cancelled", "Restart or power off: not carried out"} {
		if !strings.Contains(audit, want) {
			t.Fatal("missing", want)
		}
	}
	auditor := catalogBrowserLogin(t, f, "auditor")
	if code, _ := catalogBrowserCall(t, f, auditor, "GET", "/admin/system/power", nil); code != 403 {
		t.Fatal("open to other roles", code)
	}
}

func writePowerStatus(t *testing.T, dir string, st hostpower.Status) {
	t.Helper()
	data, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "status.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestPowerRecordsTheOutcomeAfterTheNextStart(t *testing.T) {
	f, dir := powerFixture(t)
	ctx := context.Background()
	h := &powerHandoff{dir: dir, bootID: "boot-2", booted: time.Now().UTC().Add(-time.Minute), store: f.server.state}
	st := hostpower.Status{Action: hostpower.Restart, Actor: "bootstrap-admin", State: hostpower.Accepted, BootID: "boot-2", At: time.Now().UTC().Add(-2 * time.Minute)}
	admin := catalogBrowserLogin(t, f, "admin")
	finished := func() int {
		_, body := catalogBrowserCall(t, f, admin, "GET", "/admin/audit", nil)
		return strings.Count(body, "System change finished")
	}
	writePowerStatus(t, dir, st) // the server restarted, the system did not
	if !h.arrive(ctx) || finished() != 0 {
		t.Fatal("outcome without a restart")
	}
	st.BootID = "boot-1"
	writePowerStatus(t, dir, st)
	if !h.arrive(ctx) || !h.arrive(ctx) || finished() != 1 {
		t.Fatal("outcome", finished())
	}
	if _, err := os.Stat(filepath.Join(dir, "status.json")); err == nil {
		t.Fatal("status kept")
	}
}

func TestPowerGivesUpInsteadOfHoldingJobsForever(t *testing.T) {
	f, dir := powerFixture(t)
	ctx := context.Background()
	store := f.server.state
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	h := &powerHandoff{dir: dir, bootID: "boot-2", store: store}
	recall := func(context.Context) {}
	if _, err := store.ClaimNext(ctx, time.Now().UTC(), 8, time.Minute); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	start := func() {
		if code, problem := h.start(ctx, state.LocalVaultCaller(), "bootstrap-admin", hostpower.Off); code != 200 {
			t.Fatal(code, problem)
		}
	}
	start()
	h.step(ctx, now.Add(30*time.Second), recall)
	if h.pending == nil || !h.pending.sent.IsZero() {
		t.Fatal("did not wait for the job")
	}
	h.step(ctx, now.Add(powerWait+time.Minute), recall)
	if h.pending != nil || store.IntakeHeld() || h.problem == "" {
		t.Fatal("still waiting")
	}
	// An expired lease belongs to nobody and holds nothing up.
	start()
	h.step(ctx, now.Add(2*time.Minute), recall)
	if h.pending == nil || h.pending.sent.IsZero() {
		t.Fatal("held up by an expired lease")
	}
	h.step(ctx, now.Add(4*time.Minute), recall)
	if h.pending != nil || store.IntakeHeld() {
		t.Fatal("no answer must release the jobs")
	}
}

func TestPowerRestartTakesNewPlansAlong(t *testing.T) {
	f := newPlanFixture(t, "a")
	o := f.owner(t)
	f.store.HoldIntake()
	if o.idle(context.Background()) {
		t.Fatal("server restart would drop the pending system restart")
	}
	f.store.ReleaseIntake()
	if !o.idle(context.Background()) {
		t.Fatal("not idle")
	}
}
