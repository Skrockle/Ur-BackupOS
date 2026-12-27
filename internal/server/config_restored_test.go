package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/configbackup"
	"ur-backupos/internal/spool"
	"ur-backupos/internal/state"
)

func restoredRecord() RestoredConfig {
	now := time.Now().UTC().Truncate(time.Second)
	return RestoredConfig{At: now, Created: now.Add(-24 * time.Hour), Name: "nas", Content: strings.Repeat("a", 64), Actor: "bootstrap-admin"}
}

func TestFinishedRestoreRebuildsPlansAndClosesTheDoor(t *testing.T) {
	f := newPlanFixture(t, "a", "b")
	f.create(t, "a")
	f.create(t, "b")
	job, _, _ := hungRestore(t, f, "a")
	newDisk(t, f, "a")
	newDisk(t, f, "b")
	os.RemoveAll(f.cfg.AgentPlans.completion())
	failing := "b"
	rebuild := func(_ context.Context, _ Config, id string) (RebuiltPlan, error) {
		if id == failing {
			return RebuiltPlan{}, ErrPlanLauncher
		}
		return f.rebuild(id)
	}
	ctx := context.Background()
	problems, err := finishConfigRestore(ctx, f.cfg, restoredRecord(), rebuild)
	if err != nil || len(problems) != 1 || !strings.HasPrefix(problems[0], "b: ") {
		t.Fatal(problems, err)
	}
	store, err := state.Open(ctx, f.cfg.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	gate := openRestoredGate(f.cfg, store)
	if r := gate.last(); !gate.closed() || r == nil || !reflect.DeepEqual(r.Blocked, []string{"b"}) || len(r.Waiting) != 0 {
		t.Fatalf("%+v", gate.last())
	}
	inventory, err := store.Inventory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range inventory {
		if c.ID == job && (c.State == "running" || c.State == "reconciling") {
			t.Fatal("interrupted restore still open")
		}
	}
	// Nothing starts before the release, whatever else holds or resumes.
	if err = store.Enqueue(ctx, state.Job{ID: "next", PolicyID: "a"}); err != nil {
		t.Fatal(err)
	}
	if c, err := store.ClaimNext(ctx, time.Now().UTC(), 8, time.Minute); err == nil {
		t.Fatal("started", c.ID)
	}
	if err = gate.release("admin", time.Now().UTC()); err != nil || gate.closed() {
		t.Fatal(err)
	}
	if c, err := store.ClaimNext(ctx, time.Now().UTC(), 8, time.Minute); err != nil || c.ID != "next" {
		t.Fatal(c.ID, err)
	}
	if openRestoredGate(f.cfg, store).closed() {
		t.Fatal("release forgotten")
	}
	if err = os.WriteFile(gate.path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if gate = openRestoredGate(f.cfg, store); !gate.closed() || gate.release("admin", time.Now().UTC()) != nil || openRestoredGate(f.cfg, store).closed() {
		t.Fatal("damaged record")
	}
}

func TestComputersWaitForTheirRelease(t *testing.T) {
	record := restoredRecord()
	record.Waiting, record.Blocked = []string{"alpha"}, []string{"plan-x"}
	dir := t.TempDir()
	os.Chmod(dir, 0o700)
	f := browserFixtureWithConfig(t, false, false, func(c *Config) {
		c.ConfigDir, c.ConfigSpoolDir = dir, dir
		if err := spool.Write(restoredConfigFile(*c), record, 0o600); err != nil {
			t.Fatal(err)
		}
	})
	enroll := func(name string) (int, string) {
		t.Helper()
		r, _ := http.NewRequest("POST", f.URL+"/api/v1/identities/enroll", strings.NewReader("{}"))
		res, err := f.client(t, name).Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		return res.StatusCode, res.Header.Get("Retry-After")
	}
	if code, wait := enroll("agent"); code != 503 || wait != "60" {
		t.Fatal(code, wait)
	}
	r, _ := http.NewRequest("GET", f.URL+"/api/v1/agent/jobs", nil)
	res, err := f.client(t, "agent").Do(r)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 503 {
		t.Fatal("computer let in", res.StatusCode)
	}
	admin := catalogBrowserLogin(t, f, "admin")
	get := func(path string) string {
		t.Helper()
		code, body := catalogBrowserCall(t, f, admin, "GET", path, nil)
		if code != 200 {
			t.Fatal(path, code, body)
		}
		return body
	}
	if body := get("/admin/overview"); !strings.Contains(body, "Computers wait for their release") {
		t.Fatal(body)
	}
	page := get("/admin/system/config")
	for _, want := range []string{`name="locked" value="agent"`, "plan-x", "nas"} {
		if !strings.Contains(page, want) {
			t.Fatal("missing", want, page)
		}
	}
	if strings.Contains(page, `value="operator"`) || strings.Contains(page, "restore/upload") {
		t.Fatal(page)
	}
	if body := get("/admin/jobs"); strings.Count(body, "Will not start any more") != 1 {
		t.Fatal(body)
	}
	if body := get("/admin/jobs/detail?id=alpha"); strings.Contains(body, "Not on this device") {
		t.Fatal(body)
	}
	view := browserView{Section: "jobs", Title: "done", Workspace: &browserWorkspace{Kind: "restore", Facts: []browserFact{{Label: "Zustand", Value: "succeeded"}}}}
	if err := f.server.state.Enqueue(context.Background(), state.Job{ID: "done", PolicyID: "alpha"}); err != nil {
		t.Fatal(err)
	}
	f.server.browser.markRestored(&view)
	if len(view.Workspace.Facts) != 1 {
		t.Fatal("open job called finished")
	}
	release := func(form url.Values) (int, string) {
		form.Set("csrf", admin.csrf)
		return catalogBrowserCall(t, f, admin, "POST", "/admin/system/config/release", form)
	}
	if code, _ := release(url.Values{"locked": {"operator"}}); code != 400 {
		t.Fatal("other identity locked", code)
	}
	if code, body := release(url.Values{"locked": {"agent"}}); code != 200 || strings.Contains(body, "config/release") {
		t.Fatal(code, body)
	}
	if code, _ := release(url.Values{}); code != 409 {
		t.Fatal("released twice", code)
	}
	if code, _ := enroll("agent"); code == 503 {
		t.Fatal("still closed")
	}
	snapshot, err := f.server.state.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(snapshot.Jobs, func(j state.Job) bool { return j.ID == "alpha" && j.State == "queued" }) {
		t.Fatal("job changed")
	}
}

func TestConfigurationIsPutBackThroughTheConsole(t *testing.T) {
	dir, keys := t.TempDir(), t.TempDir()
	os.Chmod(dir, 0o700)
	os.Chmod(keys, 0o700)
	f := browserFixtureWithConfig(t, false, false, func(c *Config) { c.ConfigDir, c.ConfigSpoolDir, c.ConfigKeyDir = dir, dir, keys })
	admin := catalogBrowserLogin(t, f, "admin")
	upload := func(fields ...uploadField) (int, string) {
		t.Helper()
		kind, body := uploadBody(fields...)
		r, _ := http.NewRequest("POST", f.URL+configUploadPath, bytes.NewReader(body))
		r.Header.Set("Content-Type", kind)
		r.Header.Set("Accept-Language", "en")
		r.Header.Set("Origin", f.URL)
		for _, c := range admin.cookies {
			r.AddCookie(c)
		}
		res, err := admin.client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(data)
	}
	call := func(method, path string, form url.Values) (int, string) {
		t.Helper()
		if form != nil {
			form.Set("csrf", admin.csrf)
		}
		return catalogBrowserCall(t, f, admin, method, "/admin/system/config"+path, form)
	}
	request := func() (r configbackup.RestoreRequest) {
		data, _ := os.ReadFile(filepath.Join(dir, configbackup.RestoreRequestFile))
		_ = json.Unmarshal(data, &r)
		return r
	}
	content := strings.Repeat("b", 64)
	answer := func(state, reason string) {
		t.Helper()
		r := request()
		st := configbackup.RestoreStatus{Action: r.Action, Actor: r.Actor, State: state, Reason: reason, Asked: r.At, At: time.Now().UTC(), Content: content}
		if state == configbackup.Done {
			st.Summary = &configbackup.Summary{Info: configbackup.Info{Name: "nas", Version: "0.9.0", Created: time.Now().UTC()}, Pool: true, Computers: 3, Accounts: []string{"justus"}, Address: "192.0.2.9", Moved: true}
		}
		if err := spool.Write(filepath.Join(dir, configbackup.RestoreStatusFile), st, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	token, key, file := uploadField{name: "csrf", value: admin.csrf}, uploadField{name: "key", value: "AGE-SECRET-KEY-1X"}, uploadField{"package", "c.age", "sealed"}
	for name, bad := range map[string][]uploadField{
		"no token": {key, file}, "no key": {token, file}, "empty key": {token, {name: "key"}, file}, "file first": {token, file, key}, "no file": {token, key},
	} {
		if code, _ := upload(bad...); code < 400 || request().Action != "" {
			t.Fatal(name, code)
		}
		for _, d := range []string{dir, keys} {
			left, _ := os.ReadDir(d)
			// The automatic copies work at the same time.
			if left = slices.DeleteFunc(left, func(e os.DirEntry) bool { return strings.HasPrefix(e.Name(), "cop") }); len(left) != 0 {
				t.Fatal(name, "left", left)
			}
		}
	}
	if code, body := upload(token, key, file); code != 303 {
		t.Fatal(code, body)
	}
	if data, err := os.ReadFile(filepath.Join(keys, configbackup.KeyFile)); err != nil || string(data) != key.value || request().Action != configbackup.ActionCheck {
		t.Fatal(err)
	}
	if code, _ := upload(token, key, file); code != 409 {
		t.Fatal("second upload", code)
	}
	answer(configbackup.Failed, "newer")
	if _, body := call("GET", "", nil); !strings.Contains(body, "newer version") || strings.Contains(body, "restore/apply") {
		t.Fatal(body)
	}
	if code, _ := call("POST", "/restore/apply", url.Values{"code": {""}, "content": {content}}); code != 409 {
		t.Fatal("refused file applied", code)
	}
	if code, _ := upload(token, key, file); code != 303 {
		t.Fatal(code)
	}
	answer(configbackup.Done, "")
	_, body := call("GET", "", nil)
	for _, want := range []string{"nas", "justus", "192.0.2.9", "Existing disks are opened", "restore/apply"} {
		if !strings.Contains(body, want) {
			t.Fatal("missing", want, body)
		}
	}
	if code, _ := call("POST", "/restore/apply", url.Values{"code": {""}, "content": {strings.Repeat("c", 64)}}); code != 409 {
		t.Fatal("other file", code)
	}
	ctx := context.Background()
	claim, err := f.server.state.ClaimNext(ctx, time.Now().UTC(), 8, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if code, body := call("POST", "/restore/apply", url.Values{"code": {""}, "content": {content}}); code != 409 || !strings.Contains(body, "still running") {
		t.Fatal("applied under a running job", code)
	}
	if err = f.server.state.Resolve(ctx, claim, time.Now().UTC(), state.Outcome{JobID: claim.ID, ExecutionID: claim.ExecutionID, Status: state.Committed, Reference: strings.Repeat("a", 64), Quiescent: true}); err != nil {
		t.Fatal(err)
	}
	if code, body := call("POST", "/restore/apply", url.Values{"code": {""}, "content": {content}}); code != 200 || !strings.Contains(body, "is being restored") {
		t.Fatal(code, body)
	}
	if r := request(); r.Action != configbackup.ActionApply || r.Content != content {
		t.Fatalf("%+v", r)
	}
	if code, _ := call("POST", "/restore/discard", url.Values{}); code != 409 {
		t.Fatal("discarded under the helper's hands", code)
	}
	answer(configbackup.Failed, "start")
	if _, body = call("GET", "", nil); !strings.Contains(body, "earlier state applies again") {
		t.Fatal(body)
	}
	if report, ok := (configRestoreReporter{f.server.browser.config}).report(); !ok || report.ok || report.change.Subject != "config-restore-failed" {
		t.Fatal(report, ok)
	}
	auditor := catalogBrowserLogin(t, f, "auditor")
	if code, _ := catalogBrowserCall(t, f, auditor, "POST", "/admin/system/config/restore/apply", url.Values{"csrf": {auditor.csrf}, "code": {""}, "content": {content}}); code != 403 {
		t.Fatal("auditor", code)
	}
}

// answerRestoreRequests plays the root helper for the live browser fixture:
// a checked file is offered, applying it stays at work.
func answerRestoreRequests(t *testing.T, dir string) {
	stop := make(chan struct{})
	t.Cleanup(func() { close(stop) })
	go func() {
		var last time.Time
		for {
			select {
			case <-stop:
				return
			case <-time.After(200 * time.Millisecond):
			}
			var made configbackup.CopyRequest
			if data, err := os.ReadFile(filepath.Join(dir, configbackup.CopyRequestFile)); err == nil && json.Unmarshal(data, &made) == nil {
				c := []configbackup.Copy{{Name: "20261226T140000Z.age", Size: 21_300}, {Name: "20261227T080000Z.age", Size: 21_800}}
				_ = spool.Write(filepath.Join(dir, configbackup.CopyStatusFile), configbackup.CopyStatus{Action: made.Action, State: configbackup.Done, Asked: made.At, At: time.Now().UTC(), Local: c[1:], Pool: c}, 0o600)
			}
			var r configbackup.RestoreRequest
			data, err := os.ReadFile(filepath.Join(dir, configbackup.RestoreRequestFile))
			if err != nil || json.Unmarshal(data, &r) != nil || r.At.Equal(last) {
				continue
			}
			last = r.At
			st := configbackup.RestoreStatus{Action: r.Action, Actor: r.Actor, State: configbackup.Done, Asked: r.At, At: time.Now().UTC(), Content: strings.Repeat("b", 64)}
			switch r.Action {
			case configbackup.ActionCheck:
				st.Summary = &configbackup.Summary{Info: configbackup.Info{Name: "nas-keller", Version: "0.9.0", Created: time.Now().UTC().Add(-26 * time.Hour)}, Pool: true, Computers: 3, Accounts: []string{"admin", "justus"}, LastBackup: time.Now().Add(-30 * time.Hour).Unix(), Address: "192.0.2.9", Moved: true}
			case configbackup.ActionApply:
				st.State = configbackup.Working
			}
			_ = spool.Write(filepath.Join(dir, configbackup.RestoreStatusFile), st, 0o600)
		}
	}()
}
