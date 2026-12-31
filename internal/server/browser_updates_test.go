package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/state"
	"ur-backupos/internal/strictjson"
	"ur-backupos/internal/sysupdate"
)

type updateLab struct {
	t                *testing.T
	dir, spool, boot string
}

// updateDirs is an appliance with version 1.0.1 and its two directories.
func updateDirs(t *testing.T) (*updateLab, func(*Config)) {
	t.Helper()
	l := &updateLab{t: t, dir: t.TempDir(), spool: t.TempDir()}
	power, share := t.TempDir(), t.TempDir()
	for _, d := range []string{l.dir, l.spool, power} {
		if err := os.Chmod(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	digest := strings.Repeat("ab", 32)
	for name, v := range map[string]any{
		"release.json": map[string]any{"version": 1, "name": "1.0.1", "minimum_version": 1},
		"payload.json": map[string]any{"source_commit": digest[:40], "files": []map[string]any{{"kind": "engine", "name": "restic", "sha256": digest}, {"kind": "engine", "name": "rustfs", "sha256": digest}}},
	} {
		data, _ := json.Marshal(v)
		if err := os.WriteFile(filepath.Join(share, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	old := systemShare
	systemShare = share
	t.Cleanup(func() { systemShare = old })
	return l, func(c *Config) { c.UpdateDir, c.UpdateSpoolDir, c.PowerSpoolDir = l.dir, l.spool, power }
}

func updateFixture(t *testing.T) (*browserFixture, *updateLab) {
	t.Helper()
	l, set := updateDirs(t)
	f := browserFixtureWithConfig(t, false, false, set)
	l.boot = f.server.browser.updates.bootID
	return f, l
}

// answer is what the root helper would report.
func (l *updateLab) answer(action, state, reason, boot string) {
	l.t.Helper()
	st := sysupdate.Status{Action: action, Actor: "bootstrap-admin", State: state, BootID: boot, At: time.Now().UTC(), Reason: reason, Release: &sysupdate.Release{Name: "1.0.2", Version: 2}}
	data, err := json.Marshal(st)
	if err != nil {
		l.t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(l.dir, "status.json"), data, 0o600); err != nil {
		l.t.Fatal(err)
	}
}

// request reads and removes the request of the console.
func (l *updateLab) request() (r sysupdate.Request) {
	l.t.Helper()
	p := filepath.Join(l.spool, "request.json")
	data, err := os.ReadFile(p)
	if err != nil {
		return r
	}
	if strictjson.Decode(data, &r) != nil || r.Check(l.boot, time.Now()) != nil {
		l.t.Fatal("invalid request ", string(data))
	}
	_ = os.Remove(p)
	return r
}

type uploadField struct{ name, file, value string }

func uploadBody(fields ...uploadField) (string, []byte) {
	var out bytes.Buffer
	form := multipart.NewWriter(&out)
	for _, f := range fields {
		var w io.Writer
		if f.file != "" {
			w, _ = form.CreateFormFile(f.name, f.file)
		} else {
			w, _ = form.CreateFormField(f.name)
		}
		_, _ = io.WriteString(w, f.value)
	}
	_ = form.Close()
	return form.FormDataContentType(), out.Bytes()
}

func TestUpdateThroughTheConsole(t *testing.T) {
	f, l := updateFixture(t)
	store := f.server.state
	admin := catalogBrowserLogin(t, f, "admin")
	upload := func(fields ...uploadField) (int, string) {
		t.Helper()
		kind, body := uploadBody(fields...)
		r, _ := http.NewRequest("POST", f.URL+"/admin/system/updates/upload", bytes.NewReader(body))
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
	call := func(method, path string) (int, string) {
		t.Helper()
		var form url.Values
		if method == "POST" {
			form = url.Values{"csrf": {admin.csrf}}
		}
		return catalogBrowserCall(t, f, admin, method, "/admin/system/updates"+path, form)
	}
	if code, body := call("GET", ""); code != 200 || !strings.Contains(body, "1.0.1") || !strings.Contains(body, "Upload update package") {
		t.Fatal(code, body)
	}
	for _, step := range []string{"/check", "/prepare", "/start", "/cancel"} {
		if code, _ := call("POST", step); code != 409 {
			t.Fatal("step without a package", step, code)
		}
	}
	stored := filepath.Join(l.dir, "package.ubos")
	token := uploadField{name: "csrf", value: admin.csrf}
	file := uploadField{"package", "2.ubos", "signed content"}
	for name, bad := range map[string][]uploadField{
		"no token":     {file},
		"wrong token":  {{name: "csrf", value: strings.Repeat("A", 43)}, file},
		"file first":   {file, token},
		"no file":      {token, {name: "package", value: "x"}},
		"empty file":   {token, {"package", "2.ubos", ""}},
		"second file":  {token, file, file},
		"other field":  {token, {"other", "2.ubos", "x"}},
		"token as csv": {{"csrf", "a.csv", admin.csrf}, file},
	} {
		if code, _ := upload(bad...); code < 400 {
			t.Fatal(name, code)
		}
		if left, _ := os.ReadDir(l.dir); len(left) != 0 || l.request().Action != "" {
			t.Fatal(name, "left something behind")
		}
	}
	full := f.server.browser.updates.free
	f.server.browser.updates.free = func(string) (uint64, error) { return uploadReserve + 5, nil }
	if code, body := upload(token, file); code != 422 || !strings.Contains(body, "does not have enough space") {
		t.Fatal(code, body)
	}
	f.server.browser.updates.free = full

	if code, body := upload(token, file); code != 303 {
		t.Fatal(code, body)
	}
	if data, err := os.ReadFile(stored); err != nil || string(data) != "signed content" {
		t.Fatal(string(data), err)
	}
	if r := l.request(); r.Action != sysupdate.ActionCheck || r.Actor != "bootstrap-admin" {
		t.Fatal(r)
	}
	if _, body := call("GET", ""); !strings.Contains(body, "Check package and signature") || strings.Contains(body, "Upload and check") {
		t.Fatal(body)
	}
	if code, _ := upload(token, file); code != 409 {
		t.Fatal("upload under the helper's hands", code)
	}
	for reason, want := range map[string]string{"signature": "signature is invalid", "restic": "restic version of the existing plans", "rustfs": "different RustFS version", "not-newer": "not newer"} {
		l.answer(sysupdate.ActionCheck, sysupdate.Failed, reason, l.boot)
		if _, body := call("GET", ""); !strings.Contains(body, want) || strings.Contains(body, "updates/prepare") {
			t.Fatal(reason, body)
		}
	}
	l.answer(sysupdate.ActionCheck, sysupdate.Checked, "", l.boot)
	if _, body := call("GET", ""); !strings.Contains(body, "1.0.2") || !strings.Contains(body, "updates/prepare") || strings.Contains(body, "updates/start") {
		t.Fatal(body)
	}
	if code, _ := call("POST", "/start"); code != 409 {
		t.Fatal("start before prepare", code)
	}
	if code, _ := call("POST", "/prepare"); code != 200 || l.request().Action != sysupdate.ActionPrepare {
		t.Fatal("prepare", code)
	}
	l.answer(sysupdate.ActionPrepare, sysupdate.Prepared, "", l.boot)

	// The switch waits for the running job and keeps new ones back.
	ctx := context.Background()
	claim, err := store.ClaimNext(ctx, time.Now().UTC(), 8, 10*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if code, body := call("POST", "/start"); code != 200 || !strings.Contains(body, "Wait for running jobs") || !strings.Contains(body, claim.ID) || !store.IntakeHeld() {
		t.Fatal(code, body)
	}
	if code, _ := catalogBrowserCall(t, f, admin, "POST", "/admin/system/power/start", url.Values{"csrf": {admin.csrf}, "id": {"restart"}}); code != 409 {
		t.Fatal("restart next to an update", code)
	}
	if _, body := catalogBrowserCall(t, f, admin, "GET", "/admin/system/power", nil); !strings.Contains(body, "Update requested") {
		t.Fatal(body)
	}
	if code, _ := call("POST", "/cancel"); code != 200 || store.IntakeHeld() || l.request().Action != "" {
		t.Fatal("cancel", code)
	}
	if code, _ := call("POST", "/start"); code != 200 {
		t.Fatal(code)
	}
	if err := store.Resolve(ctx, claim, time.Now().UTC(), state.Outcome{JobID: claim.ID, ExecutionID: claim.ExecutionID, Status: state.Committed, Reference: strings.Repeat("a", 64), Quiescent: true}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the request", func() bool { return l.request().Action == sysupdate.ActionStart })
	l.answer(sysupdate.ActionStart, sysupdate.Failed, "busy", l.boot)
	waitFor(t, "the jobs", func() bool { return !store.IntakeHeld() })
	if _, body := call("GET", ""); !strings.Contains(body, "Another system task") || !strings.Contains(body, "updates/start") {
		t.Fatal(body)
	}
	waitFor(t, "the ledger", func() bool {
		_, audit := catalogBrowserCall(t, f, admin, "GET", "/admin/audit", nil)
		return strings.Contains(audit, "Update: start cancelled") && strings.Contains(audit, "Update: failed") && strings.Contains(audit, "Update: package is valid") && strings.Contains(audit, "1.0.2")
	})
	auditor := catalogBrowserLogin(t, f, "auditor")
	if code, _ := catalogBrowserCall(t, f, auditor, "GET", "/admin/system/updates", nil); code != 403 {
		t.Fatal("open to other roles", code)
	}
}

func TestTrialIsReadOnly(t *testing.T) {
	f, l := updateFixture(t)
	admin := catalogBrowserLogin(t, f, "admin")
	source := url.Values{"csrf": {admin.csrf}, "id": {"trial-source"}, "kind": {"linux"}}
	for _, running := range []string{sysupdate.Trying, sysupdate.Working} {
		l.answer(sysupdate.ActionStart, running, "", "boot-before")
		if code, body := catalogBrowserCall(t, f, admin, "GET", "/admin/overview", nil); code != 200 || !strings.Contains(body, "The new version is being checked") {
			t.Fatal(code, body)
		}
		if code, _ := catalogBrowserCall(t, f, admin, "POST", "/admin/sources/new", source); code != 409 {
			t.Fatal("changed during the trial", code)
		}
		if code, _ := catalogBrowserCall(t, f, admin, "POST", "/admin/system/updates/prepare", url.Values{"csrf": {admin.csrf}}); code != 409 {
			t.Fatal("next update during the trial", code)
		}
		r, _ := http.NewRequest("POST", f.URL+"/api/v1/agent/renew", strings.NewReader("{}"))
		res, err := admin.client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 503 {
			t.Fatal("agent request during the trial", res.StatusCode)
		}
	}
	l.answer(sysupdate.ActionStart, sysupdate.Done, "", l.boot)
	if code, _ := catalogBrowserCall(t, f, admin, "POST", "/admin/sources/new", source); code == 409 {
		t.Fatal("still locked")
	}
}

func TestUpdateStartAsksForTheSecondFactor(t *testing.T) {
	l, set := updateDirs(t)
	f, origin, secret := accountFixture(t, set)
	l.boot = f.server.browser.updates.bootID
	chef := newAccountBrowser(t, f, origin)
	waitFor(t, "the console", func() bool {
		r, err := chef.client.Get(origin + "/admin/login")
		if err == nil {
			r.Body.Close()
		}
		return err == nil
	})
	if code, _ := chef.do("POST", "/admin/login", url.Values{"username": {"chef"}, "password": {"ein eigenes passwort"}, "code": {totpCode(t, secret, time.Now().Add(-30*time.Second))}}); code != 303 {
		t.Fatal("login", code)
	}
	l.answer(sysupdate.ActionPrepare, sysupdate.Prepared, "", l.boot)
	if _, body := chef.do("GET", "/admin/system/updates", nil); !strings.Contains(body, "Ihr Code aus der App") {
		t.Fatal(body)
	}
	for _, wrong := range []string{"", "000000"} {
		if code, _ := chef.do("POST", "/admin/system/updates/start", url.Values{"code": {wrong}}); code != 401 || f.server.state.IntakeHeld() {
			t.Fatal("started without the code", code)
		}
	}
	good := totpCode(t, secret, time.Now())
	if code, body := chef.do("POST", "/admin/system/updates/start", url.Values{"code": {good}}); code != 200 {
		t.Fatal(code, body)
	}
	if code, _ := chef.do("POST", "/admin/system/updates/start", url.Values{"code": {good}}); code != 401 {
		t.Fatal("code used twice", code)
	}
}

func TestLoaderOnTheUpdatesPage(t *testing.T) {
	f, l := updateFixture(t)
	admin := catalogBrowserLogin(t, f, "admin")
	page := func() string {
		t.Helper()
		r, _ := http.NewRequest("GET", f.URL+"/admin/system/updates", nil)
		r.Header.Set("Accept-Language", "de")
		for _, c := range admin.cookies {
			r.AddCookie(c)
		}
		res, err := admin.client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		return string(body)
	}
	if strings.Contains(page(), "Startlader") {
		t.Fatal("claims to know the boot loader")
	}
	for _, c := range []struct{ state, reason, want string }{
		{sysupdate.LoaderCurrent, "", "<dd>Aktuell</dd>"},
		{sysupdate.LoaderWaiting, "", "Wird beim nächsten Neustart erneuert"},
		{sysupdate.LoaderOld, sysupdate.LoaderNoVariables, "UEFI-Einstellungen"},
		{sysupdate.LoaderOld, sysupdate.LoaderOtherStart, "nicht über den eigenen Eintrag"},
		{sysupdate.LoaderOld, sysupdate.LoaderNoSpace, "fehlt der Platz"},
		{sysupdate.LoaderOld, sysupdate.LoaderRefused, "nicht gestartet"},
		{sysupdate.LoaderOld, "something", "noch einmal versucht"},
	} {
		data, _ := json.Marshal(sysupdate.Loader{State: c.state, Reason: c.reason, At: time.Now().UTC()})
		if err := os.WriteFile(filepath.Join(l.dir, sysupdate.LoaderFile), data, 0o600); err != nil {
			t.Fatal(err)
		}
		if got := page(); !strings.Contains(got, c.want) || strings.Contains(got, "Nicht erneuert") != (c.state == sysupdate.LoaderOld) {
			t.Fatal(c, got)
		}
	}
}
