package server

import (
	"crypto/tls"
	"crypto/x509"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestPasswordGateLocksAfterRepeatedFailures(t *testing.T) {
	g := newPasswordGate(&TestPasswordLogin{Username: "admin", Password: "admin"})
	now := time.Now()
	g.now = func() time.Time { return now }
	for i := 0; i < passwordFailuresMax; i++ {
		if ok, locked := g.check("admin", "wrong"); ok || locked {
			t.Fatal("early lock or success", i)
		}
	}
	if ok, locked := g.check("admin", "admin"); ok || !locked {
		t.Fatal("correct password must not bypass the lockout")
	}
	now = now.Add(passwordLockout + time.Second)
	if ok, locked := g.check("admin", "admin"); !ok || locked {
		t.Fatal("lockout did not expire")
	}
}

func TestTestPasswordLoginIsConsoleOnlyAndOptIn(t *testing.T) {
	// Off by default: without the switch a certificate-less client is refused at TLS.
	off := liveBrowserFixture(t)
	plain := func(f *browserFixture) *http.Client {
		roots := x509.NewCertPool()
		roots.AppendCertsFromPEM(f.ca.certPEM)
		tr := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS13}}
		t.Cleanup(tr.CloseIdleConnections)
		return &http.Client{Transport: tr, Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	if res, err := plain(off).Get(off.URL + "/admin/login"); err == nil {
		res.Body.Close()
		if res.StatusCode == 200 {
			t.Fatal("certificate-less access without the test switch")
		}
	}

	on := browserFixtureWithConfig(t, false, false, func(c *Config) {
		c.TestPasswordLogin = &TestPasswordLogin{Username: "admin", Password: "s3cret-test", ClientFingerprint: c.Clients[0].Fingerprint}
	})
	client := plain(on)
	post := func(path string, form url.Values) (*http.Response, string) {
		r, _ := http.NewRequest("POST", on.URL+path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", on.URL)
		res, err := client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(res.Body)
		res.Body.Close()
		return res, string(data)
	}
	res, err := client.Get(on.URL + "/admin/login")
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || !strings.Contains(string(page), `name="password"`) || strings.Contains(string(page), "bootstrap-admin") {
		t.Fatal("password form missing or identity disclosed", res.StatusCode, strings.Contains(string(page), `name="password"`), strings.Contains(string(page), "bootstrap-admin"))
	}
	if res, _ = post("/admin/login", url.Values{"username": {"admin"}, "password": {"wrong"}}); res.StatusCode != 401 {
		t.Fatal("wrong password accepted", res.StatusCode)
	}
	if res, _ = post("/admin/login", url.Values{}); res.StatusCode == 303 {
		t.Fatal("empty credentials accepted")
	}
	if res, _ = post("/admin/login", url.Values{"username": {"admin"}, "password": {"s3cret-test"}}); res.StatusCode != 303 {
		t.Fatal("valid password rejected", res.StatusCode)
	}
	cookies := res.Cookies()
	r, _ := http.NewRequest("GET", on.URL+"/admin/overview", nil)
	for _, c := range cookies {
		r.AddCookie(c)
	}
	res2, err := client.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	res2.Body.Close()
	if res2.StatusCode != 200 {
		t.Fatal("session from password login unusable", res2.StatusCode)
	}
	// Without a session the console redirects to login; API routes stay closed.
	if res3, err := client.Get(on.URL + "/admin/overview"); err != nil || res3.StatusCode != 303 {
		t.Fatal("console open without session")
	}
	if res4, err := client.Get(on.URL + "/api/v1/status"); err != nil || res4.StatusCode != 401 {
		t.Fatal("API reachable without certificate")
	}
}
