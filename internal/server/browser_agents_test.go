package server

import (
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// separateConsole is a server whose console has its own listener; the session
// belongs to its administrator. f.URL is the console, api the agents' address.
func separateConsole(t *testing.T, change func(*Config)) (f *browserFixture, s catalogBrowserSession, api string) {
	t.Helper()
	web := freeLoopback(t)
	f = browserFixtureWithConfig(t, false, false, func(c *Config) {
		c.WebListen, c.BrowserOrigin = web, "https://"+web
		c.TestPasswordLogin = &TestPasswordLogin{Username: "admin", Password: "s3cret-test", ClientFingerprint: c.Clients[0].Fingerprint}
		if change != nil {
			change(c)
		}
	})
	api, f.URL = strings.TrimPrefix(f.URL, "https://"), "https://"+web
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(f.ca.certPEM)
	tr := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS13}}
	t.Cleanup(tr.CloseIdleConnections)
	s.client = &http.Client{Transport: tr, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	var res *http.Response
	var err error
	for i := 0; i < 50; i++ {
		r, _ := http.NewRequest("POST", f.URL+"/admin/login", strings.NewReader(url.Values{"username": {"admin"}, "password": {"s3cret-test"}}.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", f.URL)
		if res, err = s.client.Do(r); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil || res.StatusCode != 303 {
		t.Fatal("login on web listener", err)
	}
	res.Body.Close()
	s.cookies = res.Cookies()
	for _, c := range s.cookies {
		if c.Name == csrfCookieName {
			s.csrf = c.Value
		}
	}
	return f, s, api
}

// The agent interface does not exist on the console's listener.
func TestAgentConfigUsesTheAgentListener(t *testing.T) {
	f, admin, api := separateConsole(t, nil)
	fresh := issue(t, &f.ca, 90, x509.ExtKeyUsageClientAuth, false)
	code, body := catalogBrowserCall(t, f, admin, "POST", "/admin/agents/connect", url.Values{"csrf": {admin.csrf}, "source": {"hidden"}, "target": {"hidden"}, "certificate": {string(fresh.certPEM)}})
	if code != 200 || !strings.Contains(body, "https://"+api+"/api/v1/identities/enroll") || !strings.Contains(body, "&#34;controller_urls&#34;: [\n    &#34;https://"+api+"&#34;") || strings.Contains(body, "https://"+strings.TrimPrefix(f.URL, "https://")) {
		t.Fatal("agent sent to the console listener", code)
	}
}

// Without a server CA the certificate itself is the anchor. One that agents
// would refuse gives no token and no configuration, only its reason.
func TestAgentInvitationNeedsAUsableServerCertificate(t *testing.T) {
	f, admin, _ := separateConsole(t, nil)
	fresh := issue(t, &f.ca, 90, x509.ExtKeyUsageClientAuth, false)
	invite := func() (int, string) {
		return catalogBrowserCall(t, f, admin, "POST", "/admin/agents/connect", url.Values{"csrf": {admin.csrf}, "source": {"hidden"}, "target": {"hidden"}, "certificate": {string(fresh.certPEM)}})
	}
	good := f.server.browser.agentEndpoint
	f.server.browser.agentEndpoint = func(now time.Time) (AgentEndpoint, error) { return good(now.Add(20 * 365 * 24 * time.Hour)) }
	if code, body := invite(); code != 503 || !strings.Contains(body, "would refuse the certificate") || strings.Contains(body, "/enroll") {
		t.Fatal("unusable certificate not shown", code)
	}
	f.server.browser.agentEndpoint = good
	if code, body := invite(); code != 200 || !strings.Contains(body, "BEGIN CERTIFICATE") {
		t.Fatal("old appliance cannot invite", code)
	}
}

func TestAgentConnectPageInvitesOnlyVerifiedCertificates(t *testing.T) {
	f := liveBrowserFixture(t)
	admin := catalogBrowserLogin(t, f, "admin")
	post := func(c catalogBrowserSession, v url.Values) (int, string) {
		v.Set("csrf", c.csrf)
		return catalogBrowserCall(t, f, c, "POST", "/admin/agents/connect", v)
	}
	if code, body := catalogBrowserCall(t, f, admin, "GET", connectPath, nil); code != 200 || !strings.Contains(body, "Invite an external certificate") || !strings.Contains(body, `<details class="more expert" open>`) {
		t.Fatal("page", code)
	}
	fresh := issue(t, &f.ca, 90, x509.ExtKeyUsageClientAuth, false)
	good := url.Values{"source": {"hidden"}, "target": {"hidden"}, "certificate": {string(fresh.certPEM)}}
	for name, bad := range map[string]url.Values{
		"garbage":        {"source": {"hidden"}, "target": {"hidden"}, "certificate": {"nope"}},
		"unknown source": {"source": {"zzz"}, "target": {"hidden"}, "certificate": {string(fresh.certPEM)}},
		"unknown target": {"source": {"hidden"}, "target": {"zzz"}, "certificate": {string(fresh.certPEM)}},
	} {
		if code, _ := post(admin, bad); code != 422 {
			t.Fatal("accepted", name, code)
		}
	}
	// A certificate already bound to a fixed identity is refused.
	boot := url.Values{"source": {"hidden"}, "target": {"hidden"}, "certificate": {string(f.peers["admin"].certPEM)}}
	if code, _ := post(admin, boot); code == 200 {
		t.Fatal("bootstrap certificate accepted")
	}
	code, body := post(admin, good)
	if code != 200 || !strings.Contains(body, "agent-hidden") || !strings.Contains(body, "/api/v1/identities/enroll") {
		t.Fatal("invite", code)
	}
	if _, body := catalogBrowserCall(t, f, admin, "GET", connectPath, nil); !strings.Contains(body, "Connected agents") || !strings.Contains(body, "agent-hidden") {
		t.Fatal("agent list")
	}
	if _, body := catalogBrowserCall(t, f, admin, "GET", "/admin/sources", nil); !strings.Contains(body, "Invitation pending") || !strings.Contains(body, "Connected") {
		t.Fatal("source connection state")
	}
	if _, body := catalogBrowserCall(t, f, admin, "GET", "/admin/overview", nil); strings.Count(body, `class="check-step done"`) != 1 || !strings.Contains(body, `href="/admin/plans">Next step: First backup</a>`) {
		t.Fatal("a connected computer does not lead on to its first backup")
	}
	if !strings.Contains(body, "Agent configuration (template)") || !strings.Contains(body, "&#34;agent_id&#34;: &#34;agent-hidden&#34;") || !strings.Contains(body, "&#34;policy_ids&#34;: [") || !strings.Contains(body, "&#34;manifest&#34;: true") {
		t.Fatal("config template")
	}
	// Source alpha already has an agent: a second one is refused.
	other := issue(t, &f.ca, 91, x509.ExtKeyUsageClientAuth, false)
	if code, _ := post(admin, url.Values{"source": {"alpha"}, "target": {"alpha"}, "certificate": {string(other.certPEM)}}); code != 409 {
		t.Fatal("second agent", code)
	}
	// Other roles may not use the page.
	op := catalogBrowserLogin(t, f, "operator")
	if code, _ := catalogBrowserCall(t, f, op, "GET", connectPath, nil); code != 403 {
		t.Fatal("operator", code)
	}
}
