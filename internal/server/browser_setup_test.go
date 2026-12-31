package server

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/secrets"
	"ur-backupos/internal/state"
	"ur-backupos/internal/testsupport"
)

func TestFirstStartInTheBrowser(t *testing.T) {
	ctx, web := context.Background(), freeLoopback(t)
	keys, home := testsupport.TempDir(t), testsupport.TempDir(t)
	if err := secrets.InitializeIdentity(filepath.Join(keys, "new")); err != nil {
		t.Fatal(err)
	}
	key, err := secrets.ReadIdentity(filepath.Join(keys, "new/identity.txt"))
	if err != nil {
		t.Fatal(err)
	}
	file, marker := filepath.Join(keys, "key"), filepath.Join(home, "marker")
	for _, name := range []string{file, marker} {
		if err = os.WriteFile(name, []byte(key+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	oldName := systemName
	systemName = func() (string, bool) { return "keller-nas", true }
	t.Cleanup(func() { systemName = oldName })
	hostSpool := filepath.Join(home, "host")
	if err = os.Mkdir(hostSpool, 0o700); err != nil {
		t.Fatal(err)
	}
	f := browserFixtureWithConfig(t, false, false, func(c *Config) {
		c.HostSpoolDir = hostSpool
		st, err := state.Initialize(ctx, filepath.Join(home, "state"))
		if err != nil {
			t.Fatal(err)
		}
		if err = errors.Join(st.OpenSetup(ctx, time.Now().UTC()), st.Close()); err != nil {
			t.Fatal(err)
		}
		c.StateDir, c.Clients = filepath.Join(home, "state"), c.Clients[:1]
		c.WebListen, c.BrowserOrigin, c.ConsoleAccounts = web, "https://"+web, true
		c.RecoveryKeyFile, c.RecoveryKeyMarker = file, marker
	}, false)
	origin := "https://" + web
	first, second := newAccountBrowser(t, f, origin), newAccountBrowser(t, f, origin)
	waitFor(t, "the console", func() bool {
		r, err := first.client.Get(origin + "/admin/app.css")
		if err == nil {
			r.Body.Close()
		}
		return err == nil
	})
	expect := func(a *accountBrowser, method, path string, form url.Values, want int, text string) string {
		t.Helper()
		code, body := a.do(method, path, form)
		if code != want || !strings.Contains(body, text) {
			t.Fatal(method, path, code, text, body)
		}
		return body
	}
	for _, path := range []string{"/admin/overview", "/admin/login", setupKeyPath, setupKeyFile, "/admin/setup/firewall"} {
		expect(first, "GET", path, nil, 303, setupPath)
	}
	expect(first, "GET", setupPath, nil, 200, `value="admin"`)
	expect(second, "GET", setupPath, nil, 200, `value="admin"`)
	form := func(name, password, repeat string) url.Values {
		return url.Values{"username": {name}, "password": {password}, "password2": {repeat}}
	}
	local := "keller-nas.local" + web[strings.LastIndex(web, ":"):]
	// A foreign page, also one whose name points here, creates nothing.
	for _, change := range []func(*http.Request){
		func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") },
		func(r *http.Request) { r.Header.Del("Origin") },
		func(r *http.Request) { r.Host = "evil.example"; r.Header.Set("Origin", "https://evil.example") },
		func(r *http.Request) { r.Host = local; r.Header.Set("Origin", "https://evil.example") },
		func(r *http.Request) { r.Host = local },
		func(r *http.Request) { r.Header.Set("Origin", "https://"+local) },
	} {
		r, _ := http.NewRequest("POST", origin+setupPath, strings.NewReader(form("dieb", "ein eigenes passwort", "ein eigenes passwort").Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", origin)
		change(r)
		res, err := first.client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 403 && res.StatusCode != 400 {
			t.Fatal("foreign page", res.StatusCode)
		}
	}
	// The appliance's own name works like its address.
	named, _ := http.NewRequest("POST", origin+setupPath, strings.NewReader(form("Herr Admin", "ein eigenes passwort", "ein eigenes passwort").Encode()))
	named.Host = local
	named.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	named.Header.Set("Origin", "https://"+local)
	res, err := first.client.Do(named)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 422 {
		t.Fatal("own name", res.StatusCode)
	}
	setup := func(a *accountBrowser, name, password, repeat string, want int, text string) string {
		t.Helper()
		return expect(a, "POST", setupPath, form(name, password, repeat), want, text)
	}
	setup(first, "Herr Admin", "ein eigenes passwort", "ein eigenes passwort", 422, "Kleinbuchstaben")
	setup(first, "justus", "zu kurz", "zu kurz", 422, "12 bis 256")
	setup(first, "justus", "ein eigenes passwort", "ein anderes passwort", 422, `value="justus"`)
	// The zone of the browser is taken over on a device without a setting.
	if err = os.WriteFile(filepath.Join(hostSpool, "status.json"), []byte(`{"actor":"","state":"default","setup":{"name":"keller-nas","zone":"UTC"},"at":"2026-12-31T00:00:00Z"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	own := form("justus", "ein eigenes passwort", "ein eigenes passwort")
	own.Set("zone", "Europe/Berlin")
	expect(first, "POST", setupPath, own, 303, "/admin/overview")
	if raw, err := os.ReadFile(filepath.Join(hostSpool, "request.json")); err != nil || !strings.Contains(string(raw), `"setup":{"name":"keller-nas","zone":"Europe/Berlin"}`) || !strings.Contains(string(raw), `"actor":"justus"`) {
		t.Fatal("zone not taken over", string(raw), err)
	}
	if body := setup(second, "admin", "ein eigenes passwort", "ein eigenes passwort", 409, "Bereits eingerichtet"); strings.Contains(body, "justus") {
		t.Fatal("names the administrator")
	}
	expect(second, "GET", setupPath, nil, 200, "Eingerichtet am")

	// Until the key is kept, nothing else opens; reading it needs the session.
	for _, path := range []string{"/admin/overview", "/admin/factor", "/admin/users", "/admin/setup/firewall"} {
		expect(first, "GET", path, nil, 303, setupKeyPath)
	}
	for _, path := range []string{setupKeyPath, setupKeyFile} {
		expect(second, "GET", path, nil, 303, "/admin/login")
		if body := expect(first, "GET", path, nil, 200, key); path == setupKeyFile && !strings.HasPrefix(body, "Ur-BackupOS") {
			t.Fatal(body)
		}
	}
	expect(first, "POST", setupKeyDone, url.Values{}, 422, "Zuerst bestätigen")
	if err = os.Rename(file, file+"-away"); err != nil {
		t.Fatal(err)
	}
	expect(first, "GET", setupKeyPath, nil, 200, "Neuer Schlüssel nötig")
	expect(first, "POST", setupKeyDone, url.Values{"noted": {"yes"}}, 422, "Neuer Schlüssel nötig")
	if err = os.Rename(file+"-away", file); err != nil {
		t.Fatal(err)
	}
	expect(first, "POST", setupKeyDone, url.Values{"noted": {"yes"}}, 303, "/admin/overview")
	for _, name := range []string{file, marker} {
		if _, err = os.Lstat(name); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("still there", name, err)
		}
	}
	expect(first, "GET", setupKeyPath, nil, 303, "/admin/overview")
	if body := expect(first, "GET", "/admin/audit", nil, 200, "Appliance: eingerichtet"); strings.Contains(body, key) || !strings.Contains(body, "Aufbewahrung bestätigt") {
		t.Fatal(body)
	}

	// Without a second factor the password confirms a critical step.
	expect(first, "GET", "/admin/overview", nil, 200, "Kein zweiter Faktor")
	expect(first, "POST", factorLaterPath, url.Values{}, 303, "/admin/overview")
	if _, body := first.do("GET", "/admin/overview", nil); strings.Contains(body, "Kein zweiter Faktor") {
		t.Fatal("hint is back")
	}
	expect(first, "GET", "/admin/users/new", nil, 200, `name="code" type="password"`)
	user := url.Values{"id": {"olga"}, "role": {"administrator"}, "code": {"falsches passwort"}}
	expect(first, "POST", "/admin/users/new", user, 401, "Das Passwort stimmt nicht")
	user.Set("code", "ein eigenes passwort")
	expect(first, "POST", "/admin/users/new", user, 200, "Einmalpasswort")
	expect(first, "GET", "/admin/users/password", nil, 200, `href="/admin/factor"`)
}

func TestSetupAnswersOnlyTheOwnNetwork(t *testing.T) {
	own := func() ([]net.Addr, error) {
		_, n, _ := net.ParseCIDR("198.51.100.0/24")
		return []net.Addr{n}, nil
	}
	none := func() ([]net.Addr, error) { return nil, errors.New("unknown") }
	for remote, want := range map[string]bool{"192.168.1.5:40000": true, "10.0.0.9:1": true, "127.0.0.1:1": true, "[fe80::1%eth0]:1": true, "[fd00::1]:1": true, "[::ffff:172.16.0.1]:1": true, "198.51.100.7:1": true, "203.0.113.9:1": false, "[2001:db8::1]:1": false, "": false, "kaputt": false} {
		if localPeer(remote, own) != want {
			t.Fatal(remote)
		}
	}
	if localPeer("198.51.100.7:1", none) {
		t.Fatal("unknown networks count as own")
	}
}

func TestSecondFactorIsRemovedOnlyWithItsCode(t *testing.T) {
	f, origin, secret := accountFixture(t)
	chef := newAccountBrowser(t, f, origin)
	waitFor(t, "the console", func() bool {
		r, err := chef.client.Get(origin + "/admin/login")
		if err == nil {
			r.Body.Close()
		}
		return err == nil
	})
	chef.do("POST", "/admin/login", url.Values{"username": {"chef"}, "password": {"ein eigenes passwort"}, "code": {totpCode(t, secret, time.Now().Add(-30*time.Second))}})
	if code, body := chef.do("GET", "/admin/overview", nil); code != 200 || strings.Contains(body, "Kein zweiter Faktor") {
		t.Fatal(code)
	}
	if code, _ := chef.do("POST", factorOffPath, url.Values{"code": {"ein eigenes passwort"}}); code != 401 {
		t.Fatal("removed by password", code)
	}
	if code, body := chef.do("POST", factorOffPath, url.Values{"code": {totpCode(t, secret, time.Now())}}); code != 200 || !strings.Contains(body, "Zweiter Faktor entfernt") {
		t.Fatal(code, body)
	}
	if code, body := chef.do("GET", "/admin/overview", nil); code != 303 || !strings.HasPrefix(body, "/admin/login") {
		t.Fatal("session survived", code)
	}
	if code, body := chef.do("POST", "/admin/login", url.Values{"username": {"chef"}, "password": {"ein eigenes passwort"}, "code": {""}}); code != 303 || !strings.HasPrefix(body, "/admin/overview") {
		t.Fatal(code, body)
	}
}

// Whatever the browser says, a setting stays and an unknown zone is ignored.
func TestZoneOfTheBrowserReplacesNoSetting(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	f := browserFixtureWithConfig(t, false, false, func(c *Config) { c.HostSpoolDir = dir })
	for _, c := range [][3]string{{"saved", "UTC", "Europe/Berlin"}, {"default", "UTC", "Mars/Base"}, {"default", "UTC", "../../etc/passwd"}, {"default", "UTC", ""}, {"default", "Europe/Berlin", "Europe/Berlin"}} {
		if err := os.WriteFile(filepath.Join(dir, "status.json"), []byte(`{"actor":"","state":"`+c[0]+`","setup":{"name":"nas","zone":"`+c[1]+`"},"at":"2026-12-31T00:00:00Z"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		f.server.browser.adoptZone(context.Background(), state.LocalVaultCaller(), c[2])
		if _, err := os.Lstat(filepath.Join(dir, "request.json")); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("replaced", c)
		}
	}
}
