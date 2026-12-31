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

	"filippo.io/age"

	"ur-backupos/internal/configbackup"
	"ur-backupos/internal/state"
)

func configFixture(t *testing.T) (*browserFixture, string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return browserFixtureWithConfig(t, false, false, func(c *Config) { c.ConfigDir, c.ConfigSpoolDir = dir, dir }), dir
}

// configAnswer is what the root helper would leave.
func configAnswerFile(t *testing.T, dir string, change func(*configbackup.Status)) {
	t.Helper()
	var req configbackup.Request
	data, err := os.ReadFile(filepath.Join(dir, "request.json"))
	if err != nil || json.Unmarshal(data, &req) != nil {
		t.Fatal("no request", err)
	}
	if _, err = os.Stat(filepath.Join(dir, "state/state.db")); err != nil {
		t.Fatal("no copy of the state", err)
	}
	os.RemoveAll(filepath.Join(dir, "state"))
	if err = os.WriteFile(filepath.Join(dir, "backup.age"), []byte("sealed"), 0o600); err != nil {
		t.Fatal(err)
	}
	st := configbackup.Status{State: configbackup.Done, Actor: req.Actor, Asked: req.At, At: time.Now().UTC(), Size: 6}
	if change != nil {
		change(&st)
	}
	data, _ = json.Marshal(st)
	if err = os.WriteFile(filepath.Join(dir, "status.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestConfigBackupIsMadeAndDownloaded(t *testing.T) {
	f, dir := configFixture(t)
	admin := catalogBrowserLogin(t, f, "admin")
	call := func(method, path string) (int, string) {
		t.Helper()
		var form url.Values
		if method == "POST" {
			form = url.Values{"csrf": {admin.csrf}}
		}
		return catalogBrowserCall(t, f, admin, method, "/admin/system/config"+path, form)
	}
	overview := func() string {
		_, body := catalogBrowserCall(t, f, admin, "GET", "/admin/overview", nil)
		return body
	}
	const never, stale = "Configuration never downloaded", "Configuration changed, new backup needed"
	if !strings.Contains(overview(), never) {
		t.Fatal("overview says nothing")
	}
	if code, _ := call("GET", "/download"); code != 404 {
		t.Fatal("download without a file", code)
	}
	if code, _ := catalogBrowserCall(t, f, admin, "POST", "/admin/system/config/create", url.Values{"csrf": {"x"}}); code != 403 {
		t.Fatal("form protection", code)
	}
	if code, body := call("POST", "/create"); code != 303 || body != "" {
		t.Fatal(code, body)
	}
	if _, body := call("GET", ""); !strings.Contains(body, "is being created") || !strings.Contains(body, "data-live-busy") {
		t.Fatal(body)
	}
	if code, _ := call("POST", "/create"); code != 409 {
		t.Fatal("two at once", code)
	}
	configAnswerFile(t, dir, nil)
	if _, body := call("GET", ""); !strings.Contains(body, "/admin/system/config/download") {
		t.Fatal(body)
	}
	if !strings.Contains(overview(), never) {
		t.Fatal("made is not downloaded")
	}
	if code, body := call("GET", "/download"); code != 200 || body != "sealed" {
		t.Fatal(code, body)
	}
	if body := overview(); strings.Contains(body, never) || strings.Contains(body, stale) {
		t.Fatal("still open")
	}
	if err := f.server.state.CreateConfiguration(context.Background(), state.LocalVaultCaller(), state.Configuration{Source: &state.Source{ID: "neu", Kind: "linux"}}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(overview(), stale) {
		t.Fatal("new computer not noticed")
	}
	if _, body := call("GET", ""); !strings.Contains(body, "have changed since") {
		t.Fatal(body)
	}
}

func TestConfigBackupFailuresAreShown(t *testing.T) {
	f, dir := configFixture(t)
	admin := catalogBrowserLogin(t, f, "admin")
	form := url.Values{"csrf": {admin.csrf}}
	h := f.server.browser.config
	h.free = func(string) (uint64, error) { return 1 << 20, nil }
	if code, body := catalogBrowserCall(t, f, admin, "POST", "/admin/system/config/create", form); code != 507 || !strings.Contains(body, "does not have enough space") {
		t.Fatal(code, body)
	}
	h.free = freeSpace
	if code, _ := catalogBrowserCall(t, f, admin, "POST", "/admin/system/config/create", form); code != 303 {
		t.Fatal(code)
	}
	if st := h.look(time.Now().Add(2 * time.Minute)); st.Reason != "silent" {
		t.Fatalf("%+v", st)
	}
	configAnswerFile(t, dir, func(st *configbackup.Status) { st.State, st.Reason = configbackup.Failed, "content" })
	if _, body := catalogBrowserCall(t, f, admin, "GET", "/admin/system/config", nil); !strings.Contains(body, "incomplete") || strings.Contains(body, "/download") {
		t.Fatal(body)
	}
	configAnswerFile(t, dirWithCopy(t, dir), nil)
	if _, _, ok := h.offer(time.Now().Add(time.Hour)); ok {
		t.Fatal("offered for ever")
	}
	if err := os.WriteFile(filepath.Join(dir, "backup.age"), []byte("other size"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := h.offer(time.Now()); ok {
		t.Fatal("file does not match its answer")
	}
	auditor := catalogBrowserLogin(t, f, "auditor")
	for _, path := range []string{"", "/download"} {
		if code, _ := catalogBrowserCall(t, f, auditor, "GET", "/admin/system/config"+path, nil); code != 403 {
			t.Fatal("auditor", path, code)
		}
	}
}

// offerConfigBackup shows the page of an appliance with a recovery key and a
// finished file.
func offerConfigBackup(t *testing.T, f *browserFixture, dir string) {
	t.Helper()
	h := f.server.browser.config
	h.recipient = filepath.Join(t.TempDir(), "recipient.txt")
	id, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(h.recipient, []byte(id.Recipient().String()+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err = h.create(context.Background(), "bootstrap-admin", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	configAnswerFile(t, dir, nil)
}

func dirWithCopy(t *testing.T, dir string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, "state"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "state/state.db"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestRecoveryKeyIsOnlyCompared(t *testing.T) {
	id, _ := age.GenerateX25519Identity()
	other, _ := age.GenerateX25519Identity()
	path := filepath.Join(t.TempDir(), "recipient.txt")
	if err := os.WriteFile(path, []byte(id.Recipient().String()+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := &configHandoff{recipient: path}
	key := id.String()
	for _, good := range []string{key, " " + strings.ToLower(key[:30]) + " " + key[30:] + "\n"} {
		if code, message := h.checkKey(good); code != 200 || message != "" {
			t.Error(good, code, message)
		}
	}
	for _, bad := range []string{"", "x", other.String(), id.Recipient().String()} {
		if code, _ := h.checkKey(bad); code != 422 {
			t.Error(bad, code)
		}
	}
}
