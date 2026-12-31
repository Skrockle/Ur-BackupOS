package server

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"

	"ur-backupos/internal/access"
	"ur-backupos/internal/state"
)

func TestConsoleAccountLoginNeedsFactorAndFreshIdentity(t *testing.T) {
	web := freeLoopback(t)
	ctx := context.Background()
	f := browserFixtureWithConfig(t, false, false, func(c *Config) {
		st, err := state.Open(ctx, c.StateDir)
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		if err := st.CreateConsoleAccount(ctx, access.Principal{ID: "console-admin", Role: access.Administrator}, "correct horse battery", time.Now()); err != nil {
			t.Fatal(err)
		}
		c.WebListen = web
		c.BrowserOrigin = "https://" + web
		c.ConsoleAccounts = true
	})
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(f.ca.certPEM)
	tr := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS13}}
	t.Cleanup(tr.CloseIdleConnections)
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Transport: tr, Jar: jar, Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	origin := "https://" + web
	base, _ := url.Parse(origin)
	get := func(path string) (int, string, string) {
		t.Helper()
		var res *http.Response
		var err error
		for i := 0; i < 50; i++ {
			if res, err = client.Get(origin + path); err == nil {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		return res.StatusCode, res.Header.Get("Location"), string(body)
	}
	var post func(path string, form url.Values) (int, string, string)
	post = func(path string, form url.Values) (int, string, string) {
		t.Helper()
		if path == "/admin/login" {
			status, loc, body := post(loginPath+"#", url.Values{"username": form["username"], "password": form["password"]})
			if loc != loginCodePath || form.Get("code") == "" {
				return status, loc, body
			}
			return post(loginCodePath, url.Values{"code": form["code"]})
		}
		path = strings.TrimSuffix(path, "#")
		r, _ := http.NewRequest("POST", origin+path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", origin)
		res, err := client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		return res.StatusCode, res.Header.Get("Location"), string(body)
	}
	csrf := func() string {
		for _, c := range jar.Cookies(base) {
			if c.Name == csrfCookieName {
				return c.Value
			}
		}
		return ""
	}
	login := url.Values{"username": {"console-admin"}, "password": {"correct horse battery"}, "code": {""}}

	if status, loc, _ := get("/admin/overview"); status != 303 || loc != "/admin/login" {
		t.Fatal("console open without session", status, loc)
	}
	if status, _, body := get("/admin/login"); status != 200 || strings.Contains(body, `name="code"`) || !strings.Contains(body, `name="password"`) {
		t.Fatal("account login form", status)
	}
	if status, _, _ := post("/admin/login", url.Values{"username": {"console-admin"}, "password": {"wrong password!"}, "code": {""}}); status != 401 {
		t.Fatal("wrong password accepted", status)
	}
	if status, _, _ := post("/admin/login", url.Values{"username": {"nobody"}, "password": {"correct horse battery"}, "code": {""}}); status != 401 {
		t.Fatal("unknown account accepted", status)
	}
	// First login: nothing but the form for an own password.
	if status, loc, _ := post("/admin/login", login); status != 303 || loc != "/admin/password" {
		t.Fatal("first login must lead to an own password", status, loc)
	}
	for _, path := range []string{"/admin/overview", "/admin/factor", "/admin/users/password"} {
		if status, loc, _ := get(path); status != 303 || loc != "/admin/password" {
			t.Fatal("console reachable with a start password", path, status, loc)
		}
	}
	own := func(token, password, repeat string) (int, string) {
		status, loc, _ := post("/admin/password", url.Values{"csrf": {token}, "password": {password}, "password2": {repeat}})
		return status, loc
	}
	if status, _ := own("forged", "a fresh console passphrase", "a fresh console passphrase"); status != 403 {
		t.Fatal("new password without CSRF token", status)
	}
	if status, _ := own(csrf(), "a fresh console passphrase", "a different passphrase"); status != 422 {
		t.Fatal("mismatched new passwords accepted", status)
	}
	if status, _ := own(csrf(), "correct horse battery", "correct horse battery"); status != 422 {
		t.Fatal("start password kept", status)
	}
	if status, loc := own(csrf(), "a fresh console passphrase", "a fresh console passphrase"); status != 303 || loc != "/admin/overview" {
		t.Fatal("own password", status, loc)
	}
	// The factor is an offer: the console is open.
	if status, _, body := get("/admin/overview"); status != 200 || !strings.Contains(body, "/admin/factor/later") {
		t.Fatal("console without second factor", status)
	}
	status, _, body := get("/admin/factor")
	m := regexp.MustCompile(`<code>([A-Z2-7]{32})</code>`).FindStringSubmatch(body)
	if status != 200 || m == nil || !strings.Contains(body, `<svg class="qr"`) {
		t.Fatal("enrollment page", status)
	}
	secret := m[1]
	enroll := func(token, code, password string) (int, string) {
		status, _, body := post("/admin/factor", url.Values{"csrf": {token}, "code": {code}, "password": {password}})
		return status, body
	}
	if status, body := enroll(csrf(), totpCode(t, secret, time.Now().Add(10*time.Minute)), "a fresh console passphrase"); status != 401 || !strings.Contains(body, secret) {
		t.Fatal("wrong enrollment code accepted or the secret replaced", status)
	}
	if status, _ := enroll("forged", totpCode(t, secret, time.Now()), "a fresh console passphrase"); status != 403 {
		t.Fatal("enrollment without CSRF token", status)
	}
	if status, _ := enroll(csrf(), totpCode(t, secret, time.Now()), "correct horse battery"); status != 401 {
		t.Fatal("enrollment without the password", status)
	}
	if status, body := enroll(csrf(), totpCode(t, secret, time.Now()), "a fresh console passphrase"); status != 200 || !strings.Contains(body, "neu anmelden") {
		t.Fatal("enrollment", status)
	}
	// Enrollment ended the password-only session.
	if status, loc, _ := get("/admin/overview"); status != 303 || loc != "/admin/login" {
		t.Fatal("password-only session survived enrollment", status, loc)
	}
	if status, _, _ := post("/admin/login", login); status != 401 {
		t.Fatal("start password still opens the console", status)
	}
	login.Set("password", "a fresh console passphrase")
	if status, loc, _ := post("/admin/login", login); status != 303 || loc != loginCodePath {
		t.Fatal("right password does not ask for the code", status, loc)
	}
	if status, loc, _ := get("/admin/overview"); status != 303 || loc != "/admin/login" {
		t.Fatal("password alone opened the console", status, loc)
	}
	// The enrollment step is used; the next step is accepted within skew.
	login.Set("code", totpCode(t, secret, time.Now().Add(30*time.Second)))
	if status, loc, _ := post("/admin/login", login); status != 303 || loc != "/admin/overview" {
		t.Fatal("login with password and code", status, loc)
	}
	if status, _, body := get("/admin/overview"); status != 200 || !strings.Contains(body, "console-admin") {
		t.Fatal("console after full login", status)
	}
	// A used code is never accepted again.
	if status, _, _ := post("/admin/login", login); status != 401 {
		t.Fatal("replayed code accepted", status)
	}
	// Revocation takes effect on the next request, without a new login.
	if err := f.server.state.RevokeIdentity(ctx, "console-admin", time.Now()); err != nil {
		t.Fatal(err)
	}
	if status, loc, _ := get("/admin/overview"); status != 303 || loc != "/admin/login" {
		t.Fatal("revoked account kept its session", status, loc)
	}
}

func totpCode(t *testing.T, secret string, at time.Time) string {
	t.Helper()
	code, err := totp.GenerateCodeCustom(secret, at, totp.ValidateOpts{Period: 30, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1})
	if err != nil {
		t.Fatal(err)
	}
	return code
}

// earlierCode is the code of the period before this one, so that the current
// one stays free for a later step. It ends with this period: on a loaded
// machine a sign-in begun in its last seconds would come too late.
func earlierCode(t *testing.T, secret string) string {
	t.Helper()
	awaitPeriod()
	return totpCode(t, secret, time.Now().Add(-30*time.Second))
}

func awaitPeriod() {
	if left := time.Until(time.Now().Truncate(30 * time.Second).Add(30 * time.Second)); left < 10*time.Second {
		time.Sleep(left)
	}
}

func TestConsoleAccountsConfigurationIsStrict(t *testing.T) {
	cfg, _, _, _ := fixture(t)
	for _, c := range []func(*Config){
		func(c *Config) { c.ConsoleAccounts = true },
		func(c *Config) {
			c.WebListen = "127.0.0.1:9443"
			c.BrowserOrigin = "https://127.0.0.1:9443"
			c.ConsoleAccounts = true
			c.TestPasswordLogin = &TestPasswordLogin{Username: "admin", Password: "s3cret-test", ClientFingerprint: c.Clients[0].Fingerprint}
		},
		func(c *Config) {
			c.WebListen = "127.0.0.1:9443"
			c.BrowserOrigin = "https://127.0.0.1:9443"
			c.ConsoleAccounts = true
			c.ManagedIdentities = false
		},
	} {
		bad := cfg
		c(&bad)
		if s, err := New(bad); err == nil {
			s.Close()
			t.Fatal("invalid console account configuration accepted")
		}
	}
}

func TestConsoleAccountLoginNeedsOwnOrigin(t *testing.T) {
	web := freeLoopback(t)
	ctx := context.Background()
	f := browserFixtureWithConfig(t, false, false, func(c *Config) {
		st, err := state.Open(ctx, c.StateDir)
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		if err := st.CreateConsoleAccount(ctx, access.Principal{ID: "console-admin", Role: access.Administrator}, "correct horse battery", time.Now()); err != nil {
			t.Fatal(err)
		}
		c.WebListen = web
		c.BrowserOrigin = "https://" + web
		c.ConsoleAccounts = true
	})
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(f.ca.certPEM)
	tr := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS13}}
	t.Cleanup(tr.CloseIdleConnections)
	client := &http.Client{Transport: tr, Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	form := url.Values{"username": {"console-admin"}, "password": {"correct horse battery"}}.Encode()
	for _, origin := range []string{"", "https://evil.example", "null"} {
		r, _ := http.NewRequest("POST", "https://"+web+"/admin/login", strings.NewReader(form))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		var res *http.Response
		var err error
		for i := 0; i < 50; i++ {
			if res, err = client.Do(r); err == nil {
				break
			}
			time.Sleep(20 * time.Millisecond)
			r, _ = http.NewRequest("POST", "https://"+web+"/admin/login", strings.NewReader(form))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			if origin != "" {
				r.Header.Set("Origin", origin)
			}
		}
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 403 {
			t.Fatal("login accepted from foreign origin", origin, res.StatusCode)
		}
	}
}
