package server

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"html"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/state"
)

// accountFixture is a console with an enrolled administrator "chef". Its codes
// up to now are unused, so the tests need not wait for the clock.
func accountFixture(t *testing.T, more ...func(*Config)) (*browserFixture, string, string) {
	t.Helper()
	web, secret := freeLoopback(t), ""
	ctx := context.Background()
	f := browserFixtureWithConfig(t, false, false, func(c *Config) {
		st, err := state.Open(ctx, c.StateDir)
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		past := time.Now().Add(-10 * time.Minute)
		if err = st.CreateConsoleAccount(ctx, access.Principal{ID: "chef", Role: access.Administrator}, "ein startpasswort", past); err != nil {
			t.Fatal(err)
		}
		s, err := st.ConsoleLogin(ctx, "chef", "ein startpasswort", "", past)
		if err != nil {
			t.Fatal(err)
		}
		if err = st.ReplaceOnetimePassword(ctx, s.Credential, "ein eigenes passwort", past); err != nil {
			t.Fatal(err)
		}
		if s, err = st.ConsoleLogin(ctx, "chef", "ein eigenes passwort", "", past); err != nil {
			t.Fatal(err)
		}
		uri, err := st.BeginConsoleFactor(ctx, s.Credential, past)
		if err != nil {
			t.Fatal(err)
		}
		u, _ := url.Parse(uri)
		secret = u.Query().Get("secret")
		if err = st.ConfirmConsoleFactor(ctx, s.Credential, totpCode(t, secret, past), "ein eigenes passwort", past); err != nil {
			t.Fatal(err)
		}
		c.WebListen, c.BrowserOrigin, c.ConsoleAccounts = web, "https://"+web, true
		for _, set := range more {
			set(c)
		}
	}, false)
	return f, "https://" + web, secret
}

type accountBrowser struct {
	t      *testing.T
	client *http.Client
	origin string
}

func newAccountBrowser(t *testing.T, f *browserFixture, origin string) *accountBrowser {
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(f.ca.certPEM)
	tr := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS13}}
	t.Cleanup(tr.CloseIdleConnections)
	jar, _ := cookiejar.New(nil)
	return &accountBrowser{t, &http.Client{Transport: tr, Jar: jar, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, origin}
}

func (a *accountBrowser) do(method, path string, form url.Values) (int, string) {
	a.t.Helper()
	if path == loginPath && form.Get("code") != "" {
		status, body := a.do(method, path, url.Values{"username": form["username"], "password": form["password"]})
		if status != 303 || !strings.HasPrefix(body, loginCodePath) {
			return status, body
		}
		return a.do(method, loginCodePath, url.Values{"code": form["code"]})
	}
	if path == loginPath {
		form.Del("code")
	}
	u, _ := url.Parse(a.origin)
	if form != nil && path != loginPath && path != loginCodePath {
		for _, c := range a.client.Jar.Cookies(u) {
			if c.Name == csrfCookieName {
				form.Set("csrf", c.Value)
			}
		}
	}
	r, _ := http.NewRequest(method, a.origin+path, strings.NewReader(form.Encode()))
	r.Header.Set("Accept-Language", "de")
	if form != nil {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", a.origin)
	}
	res, err := a.client.Do(r)
	if err != nil {
		a.t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	return res.StatusCode, res.Header.Get("Location") + html.UnescapeString(string(body))
}

func TestUsersAreManagedWithASecondFactor(t *testing.T) {
	f, origin, secret := accountFixture(t)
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
	code, body := chef.do("GET", "/admin/users", nil)
	if code != 200 || !strings.Contains(body, `href="/admin/users/password">chef</a>`) || !strings.Contains(body, "/admin/users/new") {
		t.Fatal(code, body)
	}
	form := url.Values{"id": {"olga"}, "role": {"backupoperator"}, "source": {"alpha", "hidden"}, "target": {"alpha"}, "code": {"000000"}}
	if code, body = chef.do("POST", "/admin/users/new", form); code != 401 || !strings.Contains(body, `value="olga"`) || !strings.Contains(body, `value="hidden" checked`) {
		t.Fatal("wrong code", code, body)
	}
	form.Del("target")
	if code, _ = chef.do("POST", "/admin/users/new", form); code != 422 {
		t.Fatal("operator without target", code)
	}
	form["target"], form["code"] = []string{"alpha"}, []string{totpCode(t, secret, time.Now())}
	code, body = chef.do("POST", "/admin/users/new", form)
	m := regexp.MustCompile(`<code>([a-z2-9]{5}(?:-[a-z2-9]{5}){3})</code>`).FindStringSubmatch(body)
	if code != 200 || m == nil {
		t.Fatal(code, body)
	}
	if code, body = chef.do("POST", "/admin/users/new", form); code != 401 || strings.Contains(body, m[1]) {
		t.Fatal("reload shows a password", code)
	}
	if code, body = chef.do("GET", "/admin/users", nil); !strings.Contains(body, "alpha, hidden") || !strings.Contains(body, "Wartet auf erste Anmeldung") {
		t.Fatal(code, body)
	}
	if code, body = chef.do("GET", "/admin/users/detail?id=chef", nil); code != 200 || strings.Contains(body, "/admin/users/remove") {
		t.Fatal("own account offers changes", code)
	}
	if code, _ = chef.do("GET", "/admin/users/detail?id=nobody", nil); code != 404 {
		t.Fatal(code)
	}
	if code, body = chef.do("GET", "/admin/identities", nil); code != 200 || strings.Contains(body, "/admin/identities/revoke?id=olga") || !strings.Contains(body, "/admin/identities/revoke?id=agent") {
		t.Fatal("identity list", code, body)
	}

	olga := newAccountBrowser(t, f, origin)
	if code, body = olga.do("POST", "/admin/login", url.Values{"username": {"olga"}, "password": {m[1]}, "code": {""}}); code != 303 || !strings.Contains(body, "/admin/password") {
		t.Fatal("one-time password", code, body)
	}
	if code, body = olga.do("GET", "/admin/users", nil); code != 303 {
		t.Fatal("console before an own password", code)
	}
	if code, body = chef.do("POST", "/admin/users/disable", url.Values{"id": {"olga"}, "code": {totpCode(t, secret, time.Now().Add(30*time.Second))}}); code != 303 {
		t.Fatal("disable", code, body)
	}
	if code, body = olga.do("GET", "/admin/password", nil); code != 303 || !strings.Contains(body, "/admin/login") {
		t.Fatal("session of a disabled account", code)
	}
	if code, body = chef.do("GET", "/admin/audit", nil); !strings.Contains(body, "Benutzer: angelegt") || !strings.Contains(body, "Benutzer: gesperrt") || strings.Contains(body, m[1]) {
		t.Fatal(code, body)
	}
}

func TestOwnPasswordIsOpenToEveryAccount(t *testing.T) {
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
	form := url.Values{"old": {"ein eigenes passwort"}, "password": {"ein neues passwort"}, "password2": {"etwas anderes hier"}, "code": {totpCode(t, secret, time.Now())}}
	if code, _ := chef.do("POST", "/admin/users/password", form); code != 422 {
		t.Fatal("different repetition", code)
	}
	form.Set("password2", "ein neues passwort")
	if code, body := chef.do("POST", "/admin/users/password", form); code != 303 || !strings.HasPrefix(body, "/admin/login") {
		t.Fatal(code, body)
	}
	if code, body := chef.do("GET", "/admin/overview", nil); code != 303 || !strings.HasPrefix(body, "/admin/login") {
		t.Fatal("session survived", code)
	}
}
