package server

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"ur-backupos/internal/state"
)

func TestBrowserRequiresExplicitOriginSessionAndCSRF(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("native state unsupported")
	}
	cfg, ca, admin, _ := fixture(t)
	listener, e := net.Listen("tcp", cfg.Listen)
	if e != nil {
		t.Fatal(e)
	}
	cfg.Listen = listener.Addr().String()
	cfg.BrowserOrigin = "https://" + cfg.Listen
	cfg.Clients = []Client{{ID: "bootstrap-admin", Fingerprint: fingerprint(admin), Role: "administrator"}}
	cfg.StateDir = filepath.Join(t.TempDir(), "state")
	st, e := state.Initialize(context.Background(), cfg.StateDir)
	if e != nil {
		t.Fatal(e)
	}
	st.Close()
	s, e := New(cfg)
	if e != nil {
		listener.Close()
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx, listener) }()
	defer func() {
		cancel()
		if e := <-done; e != nil {
			t.Error(e)
		}
	}()
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(ca.certPEM)
	tr := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, Certificates: []tls.Certificate{admin.cert}, MinVersion: tls.VersionTLS13}}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	request := func(method, path, body, origin string, cookies []*http.Cookie) *http.Response {
		t.Helper()
		r, _ := http.NewRequest(method, cfg.BrowserOrigin+path, strings.NewReader(body))
		if method == "POST" {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			if origin != "" {
				r.Header.Set("Origin", origin)
			}
		}
		for _, c := range cookies {
			r.AddCookie(c)
		}
		res, e := client.Do(r)
		if e != nil {
			t.Fatal(e)
		}
		return res
	}
	check := func(res *http.Response, status int) string {
		t.Helper()
		b, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != status {
			t.Fatalf("status %d wanted %d", res.StatusCode, status)
		}
		return string(b)
	}
	check(request("GET", "/admin/overview", "", "", nil), 303)
	check(request("POST", "/admin/login", "", "https://other.invalid", nil), 403)
	res := request("POST", "/admin/login", "", cfg.BrowserOrigin, nil)
	cookies := res.Cookies()
	check(res, 303)
	if len(cookies) != 2 {
		t.Fatal("session and CSRF cookie required")
	}
	var csrf string
	for _, c := range cookies {
		if !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/" {
			t.Fatal("unsafe cookie")
		}
		if c.Name == "__Host-urbackupos-csrf" {
			csrf = c.Value
		}
	}
	body := check(request("GET", "/admin/overview", "", "", cookies), 200)
	if !strings.Contains(body, "Keine Backupfreigabe") || !strings.Contains(body, "bootstrap-admin") || strings.Contains(body, "<script>") {
		t.Fatal("missing trustworthy view")
	}
	setup := check(request("GET", "/admin/plans/new", "", "", cookies), 200)
	if !strings.Contains(setup, `href="/admin/sources/new"`) || !strings.Contains(setup, `href="/admin/targets/new"`) {
		t.Fatal("missing first configuration path")
	}
	for _, path := range []string{"/admin/overview?token=leak", "/admin/overview?q=a&q=b"} {
		check(request("GET", path, "", "", cookies), 400)
	}
	check(request("POST", "/admin/logout", "csrf=wrong", cfg.BrowserOrigin, cookies), 403)
	check(request("POST", "/admin/logout", "csrf="+url.QueryEscape(csrf), "https://other.invalid", cookies), 403)
	check(request("POST", "/admin/logout", "csrf="+csrf+"&csrf="+csrf, cfg.BrowserOrigin, cookies), 400)
	check(request("POST", "/admin/logout", "csrf="+csrf, cfg.BrowserOrigin, cookies), 303)
	check(request("GET", "/admin/overview", "", "", cookies), 303)
}

func TestBrowserScopeBindingAndLiveRevocation(t *testing.T) {
	f := liveBrowserFixture(t)
	clients := map[string]*http.Client{}
	cookies := map[string][]*http.Cookie{}
	request := func(name, method, path, body string, jar []*http.Cookie) (int, string) {
		t.Helper()
		r, _ := http.NewRequest(method, f.URL+path, strings.NewReader(body))
		if method == "POST" {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			r.Header.Set("Origin", f.URL)
		}
		for _, c := range jar {
			r.AddCookie(c)
		}
		res, err := clients[name].Do(r)
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(res.Body)
		res.Body.Close()
		return res.StatusCode, string(data)
	}
	for _, name := range []string{"admin", "operator", "auditor", "agent"} {
		clients[name] = f.client(t, name)
		r, _ := http.NewRequest("POST", f.URL+"/admin/login", nil)
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", f.URL)
		res, err := clients[name].Do(r)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		cookies[name] = res.Cookies()
		expected := 303
		if name == "agent" {
			expected = 403
		}
		if res.StatusCode != expected {
			t.Fatalf("%s login status %d", name, res.StatusCode)
		}
	}
	for _, name := range []string{"operator", "auditor"} {
		code, body := request(name, "GET", "/admin/jobs", "", cookies[name])
		if code != 200 || !strings.Contains(body, ">alpha<") || strings.Contains(body, ">hidden<") {
			t.Fatal("cross-scope list disclosure", name, code)
		}
		expectedAudit := 403
		if name == "auditor" {
			expectedAudit = 200
		}
		code, _ = request(name, "GET", "/admin/audit", "", cookies[name])
		if code != expectedAudit {
			t.Fatal("incorrect audit role boundary", name, code)
		}
		for _, path := range []string{"/admin/identities", "/admin/identity-audit", "/admin/identities/revoke?id=auditor"} {
			code, _ := request(name, "GET", path, "", cookies[name])
			if code != 403 {
				t.Fatal("role escaped", name, path, code)
			}
		}
	}
	// A copied session and matching CSRF cookie never authenticate another cert.
	code, _ := request("auditor", "GET", "/admin/overview", "", cookies["admin"])
	if code != 303 {
		t.Fatal("session certificate binding lost")
	}
	code, body := request("admin", "GET", "/admin/identities/revoke?id=auditor", "", cookies["admin"])
	if code != 200 || !strings.Contains(body, "Alle Zertifikate") || !strings.Contains(body, "autofocus") {
		t.Fatal("missing app-owned confirmation")
	}
	csrf := ""
	for _, cookie := range cookies["admin"] {
		if cookie.Name == csrfCookieName {
			csrf = cookie.Value
		}
	}
	code, _ = request("admin", "POST", "/admin/identities/revoke", "csrf="+csrf+"&id=auditor&confirmation=wrong", cookies["admin"])
	if code != 422 {
		t.Fatal("unchecked confirmation", code)
	}
	code, _ = request("auditor", "GET", "/admin/jobs", "", cookies["auditor"])
	if code != 200 {
		t.Fatal("invalid confirmation revoked identity")
	}
	for range 2 {
		code, _ = request("admin", "POST", "/admin/identities/revoke", "csrf="+csrf+"&id=auditor&confirmation=auditor", cookies["admin"])
		if code != 303 {
			t.Fatal("revoke or idempotent retry failed", code)
		}
	}
	// Same pooled client/TLS connection and still-valid session, now revoked.
	code, _ = request("auditor", "GET", "/admin/jobs", "", cookies["auditor"])
	if code != 401 {
		t.Fatal("revoked browser retained access", code)
	}
	audit, err := f.server.state.IdentityAudit(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	revoked := 0
	for _, event := range audit.Events {
		if event.Action == "identity.revoked" {
			revoked++
			if event.Actor != "bootstrap-admin" {
				t.Fatal("actor spoof")
			}
		}
	}
	if revoked != 1 {
		t.Fatal("revoke audit duplicates", revoked)
	}
}
