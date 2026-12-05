package server

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFirewallPageWritesOnlyValidatedRequestsAndShowsStatus(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	f := browserFixtureWithConfig(t, false, false, func(c *Config) { c.FirewallSpoolDir = dir })
	admin := catalogBrowserLogin(t, f, "admin")
	post := func(path string, v url.Values) (int, string) {
		v.Set("csrf", admin.csrf)
		return catalogBrowserCall(t, f, admin, "POST", path, v)
	}
	if code, body := catalogBrowserCall(t, f, admin, "GET", "/admin/setup/firewall", nil); code != 200 || !strings.Contains(body, "Not set up") {
		t.Fatal("page", code)
	}
	// Invalid input never reaches the spool.
	for _, bad := range []url.Values{{"scope": {"networks"}, "networks": {"0.0.0.0/0"}}, {"scope": {"networks"}, "networks": {"x; reboot"}}, {"scope": {"all"}}} {
		if code, _ := post("/admin/setup/firewall/apply", bad); code != 422 {
			t.Fatal("accepted", bad)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "request.json")); err == nil {
		t.Fatal("request written for invalid input")
	}
	if code, body := post("/admin/setup/firewall/apply", url.Values{"scope": {"networks"}, "networks": {"192.168.1.9/24\n10.0.0.0/8"}}); code != 200 || !strings.Contains(body, "Test started") {
		t.Fatal("apply", code)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "request.json"))
	if !strings.Contains(string(raw), `"action":"apply"`) || !strings.Contains(string(raw), "192.168.1.0/24") {
		t.Fatal(string(raw))
	}
	// No confirmation without a running test.
	if code, _ := post("/admin/setup/firewall/confirm", url.Values{}); code != 409 {
		t.Fatal("confirm without trial", code)
	}
	exp := time.Now().Add(time.Minute).UTC().Format(time.RFC3339)
	status := `{"state":"trial","policy":{"port":9301,"scope":"networks","networks":["192.168.1.0/24"]},"digest":"d","at":"` + time.Now().UTC().Format(time.RFC3339) + `","expires_at":"` + exp + `","error":""}`
	if err := os.WriteFile(filepath.Join(dir, "status.json"), []byte(status), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, body := catalogBrowserCall(t, f, admin, "GET", "/admin/setup/firewall", nil); code != 200 || !strings.Contains(body, "Test running") || !strings.Contains(body, "Keep permanently") {
		t.Fatal("trial not shown")
	}
	// The test client is not in 192.168.1.0/24: confirming from the old
	// path must be refused.
	if code, _ := post("/admin/setup/firewall/confirm", url.Values{}); code != 409 {
		t.Fatal("confirm from outside the new networks", code)
	}
	status = strings.Replace(status, "192.168.1.0/24", "127.0.0.0/8", 1)
	if err := os.WriteFile(filepath.Join(dir, "status.json"), []byte(status), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _ := post("/admin/setup/firewall/confirm", url.Values{}); code != 200 {
		t.Fatal("confirm", code)
	}
	if raw, _ = os.ReadFile(filepath.Join(dir, "request.json")); !strings.Contains(string(raw), `"action":"confirm"`) {
		t.Fatal(string(raw))
	}
	// A spool directory open to others is refused at startup.
	open := t.TempDir()
	if _, err := newFirewallHandoff(open, 9301); err != nil {
		_ = err
	} else if err := os.Chmod(open, 0o755); err != nil {
		t.Fatal(err)
	} else if _, err := newFirewallHandoff(open, 9301); err == nil {
		t.Fatal("accepted shared spool directory")
	}
}

func TestOverviewSetupListReportsFirewallStateOnlyWhenAvailable(t *testing.T) {
	plain := browserFixtureWithConfig(t, false, false, func(c *Config) {})
	if _, body := catalogBrowserCall(t, plain, catalogBrowserLogin(t, plain, "admin"), "GET", "/admin/overview", nil); strings.Contains(body, "/admin/setup/firewall") && strings.Contains(body, "setup-checklist") && strings.Contains(body, ">Access<") {
		t.Fatal("firewall step shown without a helper")
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	f := browserFixtureWithConfig(t, false, false, func(c *Config) { c.FirewallSpoolDir = dir })
	admin := catalogBrowserLogin(t, f, "admin")
	_, body := catalogBrowserCall(t, f, admin, "GET", "/admin/overview", nil)
	if !strings.Contains(body, "/admin/setup/firewall") || !strings.Contains(body, "Not set up") {
		t.Fatal("firewall step missing")
	}
	status := `{"state":"confirmed","policy":{"port":9301,"scope":"anywhere","networks":null},"digest":"d","at":"` + time.Now().UTC().Format(time.RFC3339) + `","expires_at":null,"error":""}`
	if err := os.WriteFile(filepath.Join(dir, "status.json"), []byte(status), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, body = catalogBrowserCall(t, f, admin, "GET", "/admin/overview", nil); !strings.Contains(body, "Permanently active") || !strings.Contains(body, "check-step done") {
		t.Fatal("confirmed firewall not marked done")
	}
}

func TestExpiredTrialShowsNoActiveRulesAnywhere(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	f := browserFixtureWithConfig(t, false, false, func(c *Config) { c.FirewallSpoolDir = dir })
	admin := catalogBrowserLogin(t, f, "admin")
	past := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	status := `{"state":"trial","policy":{"port":9301,"scope":"anywhere","networks":null},"digest":"d","at":"` + past + `","expires_at":"` + past + `","error":""}`
	if err := os.WriteFile(filepath.Join(dir, "status.json"), []byte(status), 0o644); err != nil {
		t.Fatal(err)
	}
	_, page := catalogBrowserCall(t, f, admin, "GET", "/admin/setup/firewall", nil)
	if !strings.Contains(page, "Test expired") || strings.Contains(page, "9301/tcp") || strings.Contains(page, "Keep permanently") {
		t.Fatal("expired trial shown as active")
	}
	_, over := catalogBrowserCall(t, f, admin, "GET", "/admin/overview", nil)
	if !strings.Contains(over, "Test expired") || strings.Contains(over, "Test running") {
		t.Fatal("setup list ignores expiry")
	}
}
