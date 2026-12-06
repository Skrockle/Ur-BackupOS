package server

import (
	"crypto/x509"
	"net/url"
	"strings"
	"testing"
)

func TestAgentConnectPageInvitesOnlyVerifiedCertificates(t *testing.T) {
	f := liveBrowserFixture(t)
	admin := catalogBrowserLogin(t, f, "admin")
	post := func(c catalogBrowserSession, v url.Values) (int, string) {
		v.Set("csrf", c.csrf)
		return catalogBrowserCall(t, f, c, "POST", "/admin/agents/connect", v)
	}
	if code, body := catalogBrowserCall(t, f, admin, "GET", "/admin/agents/connect", nil); code != 200 || !strings.Contains(body, "Invite agent") {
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
	if _, body := catalogBrowserCall(t, f, admin, "GET", "/admin/agents/connect", nil); !strings.Contains(body, "Connected agents") || !strings.Contains(body, "agent-hidden") {
		t.Fatal("agent list")
	}
	if _, body := catalogBrowserCall(t, f, admin, "GET", "/admin/sources", nil); !strings.Contains(body, "Invitation pending") || !strings.Contains(body, "Connected") {
		t.Fatal("source connection state")
	}
	if _, body := catalogBrowserCall(t, f, admin, "GET", "/admin/overview", nil); !strings.Contains(body, "/admin/agents/connect") || !strings.Contains(body, "connected") {
		t.Fatal("setup step agents")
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
	if code, _ := catalogBrowserCall(t, f, op, "GET", "/admin/agents/connect", nil); code != 403 {
		t.Fatal("operator", code)
	}
}
