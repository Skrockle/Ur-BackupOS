package server

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func firewallFixture(t *testing.T) (*browserFixture, string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return browserFixtureWithConfig(t, false, false, func(c *Config) { c.FirewallSpoolDir = dir }), dir
}

func TestFirewallPageWritesOnlyValidatedRequestsAndShowsStatus(t *testing.T) {
	f, dir := firewallFixture(t)
	admin := catalogBrowserLogin(t, f, "admin")
	post := func(v url.Values) (int, string) {
		v.Set("csrf", admin.csrf)
		return catalogBrowserCall(t, f, admin, "POST", "/admin/setup/firewall/apply", v)
	}
	if code, body := catalogBrowserCall(t, f, admin, "GET", "/admin/setup/firewall", nil); code != 200 || !strings.Contains(body, "Unknown") {
		t.Fatal("page", code)
	}
	for _, bad := range []struct {
		code int
		form url.Values
	}{
		{422, url.Values{"web": {"networks"}, "web_networks": {"0.0.0.0/0"}, "agents": {"all"}}},
		{422, url.Values{"web": {"all"}, "agents": {"networks"}, "agents_networks": {"x; reboot"}}},
		{422, url.Values{"web": {"all"}}},
		// The browser of this test comes from 127.0.0.1.
		{409, url.Values{"web": {"networks"}, "web_networks": {"192.168.1.0/24"}, "agents": {"all"}}},
	} {
		if code, _ := post(bad.form); code != bad.code {
			t.Fatal("accepted", bad, code)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "request.json")); err == nil {
		t.Fatal("request written for refused input")
	}
	if code, body := post(url.Values{"web": {"networks"}, "web_networks": {"127.0.0.9/8\n10.0.0.0/8"}, "agents": {"all"}}); code != 303 || body != "" {
		t.Fatal("apply", code)
	}
	// The page goes on by itself and keeps what was asked for in the form.
	if _, body := catalogBrowserCall(t, f, admin, "GET", "/admin/setup/firewall", nil); !strings.Contains(body, "Being applied") || !strings.Contains(body, `data-live="fw-state"`) || !strings.Contains(body, "data-live-busy") || !strings.Contains(body, "10.0.0.0/8\n127.0.0.0/8") {
		t.Fatal("no progress", body)
	}
	if _, body := catalogBrowserCall(t, f, admin, "GET", activityPath, nil); !strings.Contains(body, "Change access") {
		t.Fatal("not among the operations")
	}
	old := time.Now().Add(-2 * handoffWait)
	if err := os.Chtimes(filepath.Join(dir, "request.json"), old, old); err != nil {
		t.Fatal(err)
	}
	if _, body := catalogBrowserCall(t, f, admin, "GET", "/admin/setup/firewall", nil); !strings.Contains(body, "The helper does not answer") || strings.Contains(body, "Being applied") {
		t.Fatal("waits for ever")
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "request.json"))
	if !strings.Contains(string(raw), `"client":"127.0.0.1"`) || !strings.Contains(string(raw), "127.0.0.0/8") || !strings.Contains(string(raw), `"actor":"bootstrap-admin"`) {
		t.Fatal(string(raw))
	}
	for state, want := range map[string]string{"saved": "Restricted", "default": "Default rule", "failed": "The last change was not applied"} {
		status := `{"actor":"bootstrap-admin","state":"` + state + `","policy":{"web":{"all":false,"networks":["10.1.0.0/16"]},"agents":{"all":true}},"at":"` + time.Now().UTC().Format(time.RFC3339) + `"}`
		if err := os.WriteFile(filepath.Join(dir, "status.json"), []byte(status), 0o644); err != nil {
			t.Fatal(err)
		}
		_, body := catalogBrowserCall(t, f, admin, "GET", "/admin/setup/firewall", nil)
		if !strings.Contains(body, want) || !strings.Contains(body, "10.1.0.0/16") {
			t.Fatal(state, "not shown")
		} else if strings.Contains(body, "Applied: ") != (state == "saved") || strings.Contains(body, "Being applied") {
			t.Fatal(state, "wrong result")
		}
		_, over := catalogBrowserCall(t, f, admin, "GET", "/admin/overview", nil)
		// Access is the first setup step; once done the next one is offered.
		_, first, _ := strings.Cut(over, "check-step")
		if strings.HasPrefix(first, " done") != (state != "failed") || strings.Contains(over, "Next step: Access") != (state == "failed") {
			t.Fatal(state, "setup list")
		}
		if state == "saved" && !strings.Contains(body, ">Next step: ") {
			t.Fatal("the result does not lead on")
		}
	}
	open := t.TempDir()
	if err := os.Chmod(open, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := newFirewallHandoff(open); err == nil {
		t.Fatal("accepted shared spool directory")
	}
}

func TestFirewallNeedsAdminAndHelper(t *testing.T) {
	plain := browserFixtureWithConfig(t, false, false, func(c *Config) {})
	if _, body := catalogBrowserCall(t, plain, catalogBrowserLogin(t, plain, "admin"), "GET", "/admin/overview", nil); strings.Contains(body, "setup-checklist") && strings.Contains(body, ">Access<") {
		t.Fatal("firewall step shown without a helper")
	}
	f, _ := firewallFixture(t)
	if code, _ := catalogBrowserCall(t, f, catalogBrowserLogin(t, f, "auditor"), "GET", "/admin/setup/firewall", nil); code != 403 {
		t.Fatal("open to other roles", code)
	}
}
