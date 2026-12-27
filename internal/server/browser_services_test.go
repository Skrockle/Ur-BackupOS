package server

import (
	"context"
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

func syntheticServices(context.Context) (map[string]serviceState, error) {
	since := time.Now().Add(-3 * time.Hour).UTC()
	run := serviceState{active: "active", sub: "running", conditions: true, loaded: true, since: since}
	once := serviceState{active: "active", sub: "exited", conditions: true, loaded: true, since: since}
	return map[string]serviceState{"urbackupos-server.service": run, "rustfs.service": {active: "failed", sub: "failed", result: "exit-code", conditions: true, loaded: true, since: since, restarts: 3},
		"urbackupos-pool-open.service": once, "chronyd.service": run, "NetworkManager.service": run, "nftables.service": {active: "inactive", sub: "dead", loaded: true}}, nil
}

func TestServicesAreReadFromAFixedList(t *testing.T) {
	var out strings.Builder
	for _, s := range serviceUnits {
		out.WriteString("NRestarts=2\nId=" + s.unit + "\nLoadState=loaded\nActiveState=active\nSubState=running\nResult=success\nStateChangeTimestamp=@1800000000\nConditionResult=yes\n\n")
	}
	states, err := parseServices(out.String())
	if s := states["rustfs.service"]; err != nil || s.restarts != 2 || s.since.Unix() != 1800000000 || !s.loaded || !s.conditions {
		t.Fatal(s, err)
	}
	if _, err = parseServices(strings.Replace(out.String(), "Id=rustfs.service", "Id=other.service", 1)); err == nil {
		t.Fatal("missing service accepted")
	}
	for want, s := range map[string]serviceState{
		"Läuft":                         {active: "active", sub: "running"},
		"Aktiv":                         {active: "active", sub: "exited"},
		"Fehler":                        {active: "failed", sub: "failed"},
		"Startet nach einem Fehler neu": {active: "activating", sub: "auto-restart"},
		"Startet":                       {active: "activating", sub: "start"},
		"Stoppt":                        {active: "deactivating", sub: "stop-sigterm"},
		"Nicht eingerichtet":            {active: "inactive", sub: "dead", loaded: true},
		"Gestoppt":                      {active: "inactive", sub: "dead", loaded: true, conditions: true},
	} {
		if got, _ := s.words(); got != want {
			t.Fatal(want, got)
		}
	}
	for _, s := range serviceUnits {
		if s.action != "" && hostpower.Unit(s.action) != s.unit {
			t.Fatal("page and helper differ", s)
		}
	}
}

func TestServiceRestartFinishesJobsFirst(t *testing.T) {
	f, dir := powerFixture(t)
	f.server.browser.services = syntheticServices
	ctx := context.Background()
	store := f.server.state
	admin := catalogBrowserLogin(t, f, "admin")
	post := func(path, id string) (int, string) {
		return catalogBrowserCall(t, f, admin, "POST", servicesPath+"/"+path, url.Values{"csrf": {admin.csrf}, "id": {id}})
	}
	page := func(path string) string {
		_, body := catalogBrowserCall(t, f, admin, "GET", path, nil)
		return body
	}
	sent := func() (r hostpower.Request, ok bool) {
		raw, err := os.ReadFile(filepath.Join(dir, "request.json"))
		return r, err == nil && strictjson.Decode(raw, &r) == nil
	}
	answer := func(state, problem string) {
		r, _ := sent()
		writePowerStatus(t, dir, hostpower.Status{Action: r.Action, Actor: r.Actor, State: state, BootID: r.BootID, At: time.Now().UTC(), Error: problem})
	}
	body := page(servicesPath)
	for _, want := range []string{"Management and jobs", "Error", "Not set up", `value="restart-server"`, `value="restart-storage"`, `value="restart-time"`, "/admin/system/journal?service=storage"} {
		if !strings.Contains(body, want) {
			t.Fatal("missing ", want, body)
		}
	}
	for _, bad := range []string{"", "restart", "off", "sshd.service", "rustfs.service"} {
		if code, _ := post("start", bad); code != 400 {
			t.Fatal("accepted", bad, code)
		}
	}
	claim, err := store.ClaimNext(ctx, time.Now().UTC(), 8, 10*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	// The time service needs no pause of the jobs.
	if code, _ := post("start", hostpower.RestartTime); code != 200 {
		t.Fatal(code)
	}
	waitFor(t, "the request", func() bool { r, ok := sent(); return ok && r.Action == hostpower.RestartTime })
	answer(hostpower.Done, "")
	waitFor(t, "the end", func() bool { return !f.server.browser.power.waiting() })
	if _, err := os.Stat(filepath.Join(dir, "status.json")); err == nil || store.IntakeHeld() {
		t.Fatal("not cleaned up")
	}
	if code, body := post("ask", hostpower.RestartStorage); code != 200 || !strings.Contains(body, "Jobs are still running") || store.IntakeHeld() {
		t.Fatal(code, body)
	}
	if code, body := post("start", hostpower.RestartStorage); code != 200 || !strings.Contains(body, "Storage: Restart requested") || !strings.Contains(body, claim.ID) {
		t.Fatal(code, body)
	}
	if code, _ := catalogBrowserCall(t, f, admin, "POST", "/admin/system/power/start", url.Values{"csrf": {admin.csrf}, "id": {"off"}}); code != 409 {
		t.Fatal("two requests", code)
	}
	if !strings.Contains(page("/admin/system/power"), "restart of a service has already been requested") {
		t.Fatal("restart page hides the request")
	}
	time.Sleep(1500 * time.Millisecond)
	if r, _ := sent(); r.Action == hostpower.RestartStorage {
		t.Fatal("request next to a running job")
	}
	if code, _ := post("cancel", ""); code != 200 || store.IntakeHeld() {
		t.Fatal(code)
	}
	if code, _ := post("start", hostpower.RestartStorage); code != 200 {
		t.Fatal(code)
	}
	if err := store.Resolve(ctx, claim, time.Now().UTC(), state.Outcome{JobID: claim.ID, ExecutionID: claim.ExecutionID, Status: state.Committed, Reference: strings.Repeat("a", 64), Quiescent: true}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the request", func() bool { r, ok := sent(); return ok && r.Action == hostpower.RestartStorage })
	answer(hostpower.Accepted, "")
	time.Sleep(1200 * time.Millisecond)
	if !f.server.browser.power.waiting() {
		t.Fatal("did not wait for the service")
	}
	answer(hostpower.Failed, "the service did not start")
	waitFor(t, "the failure", func() bool {
		return strings.Contains(page(servicesPath), "The service was not running after the restart")
	})
	if store.IntakeHeld() {
		t.Fatal("jobs stay stopped")
	}
	audit := page("/admin/audit")
	for _, want := range []string{"Restart service: time", "Restart service: storage", "Restart service: cancelled"} {
		if !strings.Contains(audit, want) {
			t.Fatal("missing ", want)
		}
	}
	f.server.browser.services = func(context.Context) (map[string]serviceState, error) { return nil, errors.New("private detail") }
	if code, body := catalogBrowserCall(t, f, admin, "GET", servicesPath, nil); code != 503 || strings.Contains(body, "private detail") {
		t.Fatal(code)
	}
	auditor := catalogBrowserLogin(t, f, "auditor")
	if code, _ := catalogBrowserCall(t, f, auditor, "GET", servicesPath, nil); code != 403 {
		t.Fatal("open to other roles", code)
	}
}

func TestServerRestartIsRecordedByTheNewServer(t *testing.T) {
	f, dir := powerFixture(t)
	ctx := context.Background()
	h := &powerHandoff{dir: dir, bootID: "boot-1", booted: time.Now().UTC().Add(-time.Hour), store: f.server.state}
	st := hostpower.Status{Action: hostpower.RestartServer, Actor: "bootstrap-admin", State: hostpower.Accepted, BootID: "boot-1", At: time.Now().UTC()}
	writePowerStatus(t, dir, st)
	if h.arrive(ctx) {
		t.Fatal("did not wait for the helper")
	}
	st.State = hostpower.Done
	writePowerStatus(t, dir, st)
	if !h.arrive(ctx) || !h.arrive(ctx) {
		t.Fatal("not recorded")
	}
	st.State, st.At = hostpower.Accepted, time.Now().UTC().Add(-serviceAnswer-time.Second)
	writePowerStatus(t, dir, st)
	if !h.arrive(ctx) {
		t.Fatal("waits forever")
	}
	admin := catalogBrowserLogin(t, f, "admin")
	_, body := catalogBrowserCall(t, f, admin, "GET", "/admin/audit", nil)
	if strings.Count(body, "Restart service: management and jobs") != 2 {
		t.Fatal(body)
	}
}
