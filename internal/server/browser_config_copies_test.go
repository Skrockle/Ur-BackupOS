package server

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/configbackup"
	"ur-backupos/internal/spool"
	"ur-backupos/internal/state"
	"ur-backupos/internal/testsupport"
)

// copyServer is a console without its own watcher; step is one look of it. The
// handoff comes after the start, or the server would watch it as well.
func copyServer(t *testing.T) (*browserFixture, *browserUI, string, func(time.Duration) configbackup.CopyRequest, func(func(*configbackup.CopyStatus))) {
	t.Helper()
	f := liveBrowserFixture(t)
	dir, keys := testsupport.TempDir(t), testsupport.TempDir(t)

	for _, d := range []string{dir, keys} {
		if err := os.Chmod(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	h, err := newConfigHandoff(dir, dir, f.server.state, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	h.keyDir = keys
	f.server.browser.config = h
	now := time.Now().UTC()
	step := func(later time.Duration) (req configbackup.CopyRequest) {
		t.Helper()
		now = now.Add(later)
		file := filepath.Join(dir, configbackup.CopyRequestFile)
		os.Remove(file)
		if err := f.server.browser.copyConfig(context.Background(), now); err != nil {
			t.Fatal(err)
		}
		if data, err := os.ReadFile(file); err == nil && json.Unmarshal(data, &req) != nil {
			t.Fatal(string(data))
		}
		return req
	}
	answer := func(change func(*configbackup.CopyStatus)) {
		t.Helper()
		c := configbackup.Copy{Name: configbackup.CopyName(now), Size: 20_000}
		st := configbackup.CopyStatus{Action: h.copied.Action, State: configbackup.Done, Asked: h.copied.At, At: now, Local: []configbackup.Copy{c}, Pool: []configbackup.Copy{c}}
		if change != nil {
			change(&st)
		}
		if err := spool.Write(filepath.Join(dir, configbackup.CopyStatusFile), st, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return f, f.server.browser, dir, step, answer
}

func TestConfigurationIsCopiedAfterChangesAndDaily(t *testing.T) {
	f, _, dir, step, answer := copyServer(t)
	if r := step(0); r.Action != configbackup.ActionMake {
		t.Fatalf("%+v", r)
	}
	if _, err := os.Stat(filepath.Join(dir, configbackup.CopySnapshot, "state.db")); err != nil {
		t.Fatal(err)
	}
	if r := step(time.Minute); r.Action != "" {
		t.Fatalf("asked twice %+v", r)
	}
	answer(nil)
	if r := step(time.Hour); r.Action != "" {
		t.Fatalf("nothing changed %+v", r)
	}
	if err := f.server.state.CreateConfiguration(context.Background(), state.LocalVaultCaller(), state.Configuration{Source: &state.Source{ID: "neu", Kind: "linux"}}); err != nil {
		t.Fatal(err)
	}
	if r := step(time.Minute); r.Action != configbackup.ActionMake {
		t.Fatalf("change not copied %+v", r)
	}
	answer(func(st *configbackup.CopyStatus) { st.State, st.Reason = configbackup.Failed, "content" })
	if r := step(time.Minute); r.Action != "" {
		t.Fatalf("no pause after a failure %+v", r)
	}
	if r := step(configCopyPause); r.Action != configbackup.ActionMake {
		t.Fatalf("failure not repeated %+v", r)
	}
	answer(func(st *configbackup.CopyStatus) { st.PoolReason = "unreachable" })
	if r := step(configCopyRetry); r.Action != configbackup.ActionPush {
		t.Fatalf("pool not tried again %+v", r)
	}
	answer(nil)
	if r := step(configCopyDaily); r.Action != configbackup.ActionMake {
		t.Fatalf("no daily copy %+v", r)
	}
	answer(nil)
	if r := step(-72 * time.Hour); r.Action != configbackup.ActionMake {
		t.Fatalf("clock set back stops the copies %+v", r)
	}
}

// Copies of the device that is gone stay until the computers are released.
func TestWaitingComputersOnlyListCopies(t *testing.T) {
	_, b, _, step, answer := copyServer(t)
	b.restored = &restoredGate{path: filepath.Join(testsupport.TempDir(t), "restored.json"), record: &RestoredConfig{At: time.Now(), Created: time.Now().Add(-72 * time.Hour)}}
	if r := step(0); r.Action != configbackup.ActionList {
		t.Fatalf("%+v", r)
	}
	answer(func(st *configbackup.CopyStatus) { st.PoolReason, st.Pool = "unreachable", nil })
	if r := step(configCopyRetry); r.Action != configbackup.ActionList {
		t.Fatalf("%+v", r)
	}
	answer(nil)
	if r := step(48 * time.Hour); r.Action != "" {
		t.Fatalf("%+v", r)
	}
	b.restored.record.Released = time.Now()
	if r := step(time.Minute); r.Action != configbackup.ActionMake {
		t.Fatalf("%+v", r)
	}
}

func TestCopyIsChosenOnThePage(t *testing.T) {
	f, b, dir, step, answer := copyServer(t)
	admin := catalogBrowserLogin(t, f, "admin")
	page := func() string {
		_, body := catalogBrowserCall(t, f, admin, "GET", "/admin/system/config", nil)
		return body
	}
	if strings.Contains(page(), "Automatic copies") {
		t.Fatal("copies shown before the first answer")
	}
	step(0)
	name := configbackup.CopyName(time.Now().Add(-time.Hour))
	answer(func(st *configbackup.CopyStatus) {
		st.Local, st.Pool = []configbackup.Copy{}, []configbackup.Copy{{Name: name, Size: 20_000}}
	})
	if body := page(); !strings.Contains(body, `value="`+name+`"`) {
		t.Fatal(body)
	}
	call := func(copy, key string) int {
		code, _ := catalogBrowserCall(t, f, admin, "POST", configCopyPath, url.Values{"csrf": {admin.csrf}, "copy": {copy}, "key": {key}})
		return code
	}
	if code := call("20200101T000000Z.age", "K"); code != 400 {
		t.Fatal(code)
	}
	if code := call(name, " "); code != 422 {
		t.Fatal(code)
	}
	if code, _ := catalogBrowserCall(t, f, admin, "POST", configCopyPath, url.Values{"csrf": {"x"}, "copy": {name}, "key": {"K"}}); code != 403 {
		t.Fatal(code)
	}
	auditor := catalogBrowserLogin(t, f, "auditor")
	if code, _ := catalogBrowserCall(t, f, auditor, "POST", configCopyPath, url.Values{"csrf": {auditor.csrf}, "copy": {name}, "key": {"K"}}); code != 403 {
		t.Fatal(code)
	}
	if _, err := os.Stat(filepath.Join(dir, configbackup.RestoreRequestFile)); err == nil {
		t.Fatal("request without permission")
	}
	if code := call(name, "KEY"); code != 303 {
		t.Fatal(code)
	}
	var req configbackup.RestoreRequest
	data, _ := os.ReadFile(filepath.Join(dir, configbackup.RestoreRequestFile))
	if json.Unmarshal(data, &req) != nil || req.Copy != name || req.Action != configbackup.ActionCheck || strings.Contains(string(data), "KEY") {
		t.Fatal(string(data))
	}
	if key, err := os.ReadFile(filepath.Join(b.config.keyDir, configbackup.KeyFile)); err != nil || string(key) != "KEY" {
		t.Fatal(err)
	}
	if code := call(name, "KEY"); code != 409 {
		t.Fatal("two at once", code)
	}
}

// On a new system disk the newest copy is the one of the empty device.
func TestNewerPoolCopyIsPreselected(t *testing.T) {
	f, b, _, step, answer := copyServer(t)
	admin := catalogBrowserLogin(t, f, "admin")
	b.restored = &restoredGate{path: filepath.Join(testsupport.TempDir(t), "restored.json"), record: &RestoredConfig{At: time.Now(), Created: time.Now().Add(-72 * time.Hour)}}
	step(0)
	lost := configbackup.CopyName(time.Now().Add(-time.Hour))
	answer(func(st *configbackup.CopyStatus) { st.Pool = []configbackup.Copy{{Name: lost, Size: 6_500_000}} })
	_, body := catalogBrowserCall(t, f, admin, "GET", "/admin/system/config", nil)
	if !strings.Contains(body, `value="`+lost+`" selected`) || strings.Count(body, " selected>") < 1 || !strings.Contains(body, "The pool holds a newer copy") {
		t.Fatal(body)
	}
}

func TestStoppedCopiesAreAnOpenPoint(t *testing.T) {
	_, b, _, step, answer := copyServer(t)
	v := browserView{Language: "en", Zone: time.UTC, CanManage: true}
	step(0)
	answer(nil)
	if _, ok := b.configCopyPoint(v, time.Now().Add(47*time.Hour)); ok {
		t.Fatal("too early")
	}
	if p, ok := b.configCopyPoint(v, time.Now().Add(49*time.Hour)); !ok || p.Text != "No recent copy of the configuration in the pool" {
		t.Fatalf("%+v", p)
	}
	answer(func(st *configbackup.CopyStatus) { st.Pool, st.PoolReason = []configbackup.Copy{}, "disk" })
	if _, ok := b.configCopyPoint(v, time.Now().Add(49*time.Hour)); !ok {
		t.Fatal("pool without any copy")
	}
}
