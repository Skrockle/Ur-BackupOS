package server

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// freeLoopback returns an address nobody listens on. Its port lies below the
// range the system hands out for port 0: a later listener of the same test, or
// of one that runs beside it, would otherwise get it now and then.
func freeLoopback(t *testing.T) string {
	t.Helper()
	for range 100 {
		l, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", 20000+rand.IntN(12000)))
		if err != nil {
			continue
		}
		defer l.Close()
		return l.Addr().String()
	}
	t.Fatal("no free port")
	return ""
}

func TestWebListenerSeparatesConsoleFromMTLS(t *testing.T) {
	web := freeLoopback(t)
	f := browserFixtureWithConfig(t, false, false, func(c *Config) {
		c.WebListen = web
		c.BrowserOrigin = "https://" + web
		c.TestPasswordLogin = &TestPasswordLogin{Username: "admin", Password: "s3cret-test", ClientFingerprint: c.Clients[0].Fingerprint}
	})
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(f.ca.certPEM)
	tr := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS13}}
	t.Cleanup(tr.CloseIdleConnections)
	plain := &http.Client{Transport: tr, Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	origin := "https://" + web
	// The console listener needs no client certificate.
	var res *http.Response
	var err error
	for i := 0; i < 50; i++ {
		if res, err = plain.Get(origin + "/admin/login"); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || !strings.Contains(string(page), `name="password"`) || res.Header.Get("Strict-Transport-Security") == "" {
		t.Fatal("console login not served on web listener", res.StatusCode)
	}
	r, _ := http.NewRequest("POST", origin+"/admin/login", strings.NewReader(url.Values{"username": {"admin"}, "password": {"s3cret-test"}}.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", origin)
	if res, err = plain.Do(r); err != nil || res.StatusCode != 303 {
		t.Fatal("login on web listener", err)
	}
	res.Body.Close()
	// API routes never exist on the web listener.
	if res, err = plain.Get(origin + "/api/v1/status"); err != nil || res.StatusCode != 404 {
		t.Fatal("API reachable on web listener")
	}
	res.Body.Close()
	// The mTLS listener still refuses certificate-less clients ...
	if res, err := plain.Get(f.URL + "/api/v1/status"); err == nil {
		res.Body.Close()
		t.Fatal("mTLS listener accepted a client without certificate")
	}
	// ... and no longer serves the console to certificate clients.
	admin, err := tls.X509KeyPair(f.peers["admin"].certPEM, f.peers["admin"].keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	ctr := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{admin}}}
	t.Cleanup(ctr.CloseIdleConnections)
	certClient := &http.Client{Transport: ctr, Timeout: 3 * time.Second}
	if res, err := certClient.Get(f.URL + "/admin/login"); err != nil || res.StatusCode != 404 {
		t.Fatal("console still on mTLS listener", err)
	}
}

func TestWebListenerConfigurationIsStrict(t *testing.T) {
	cfg, _, _, _ := fixture(t)
	for _, c := range []func(*Config){
		func(c *Config) { c.WebListen = "0.0.0.0:9443"; c.BrowserOrigin = "https://0.0.0.0:9443" },
		func(c *Config) { c.WebListen = "127.0.0.1:9443"; c.BrowserOrigin = "https://127.0.0.1:9444" },
		func(c *Config) { c.WebListen = "127.0.0.1:9443"; c.BrowserOrigin = "https://127.0.0.1:9443" }, // no login method yet
	} {
		bad := cfg
		c(&bad)
		if s, err := New(bad); err == nil {
			s.Close()
			t.Fatal("invalid web listener accepted", bad.WebListen, bad.BrowserOrigin)
		}
	}
}
