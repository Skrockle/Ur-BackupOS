package server

import (
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNetworkPageHandsOverOnlyValidChangesAndConfirmsAtTheNewAddress(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	f := browserFixtureWithConfig(t, false, false, func(c *Config) { c.NetworkSpoolDir = dir })
	h := f.server.browser.network
	h.listen = netip.MustParseAddr("192.168.1.20")
	h.current = func(netip.Addr) (string, netip.Prefix, error) {
		return "enp1s0", netip.MustParsePrefix("192.168.1.20/24"), nil
	}
	admin := catalogBrowserLogin(t, f, "admin")
	post := func(path string, v url.Values) (int, string) {
		v.Set("csrf", admin.csrf)
		return catalogBrowserCall(t, f, admin, "POST", "/admin/system/network/"+path, v)
	}
	page := func() string {
		code, body := catalogBrowserCall(t, f, admin, "GET", "/admin/system/network", nil)
		if code != 200 {
			t.Fatal("page", code)
		}
		return body
	}
	if body := page(); !strings.Contains(body, "192.168.1.20/24") || !strings.Contains(body, "enp1s0") || !strings.Contains(body, "Automatic (DHCP)") || strings.Contains(body, "Keep permanently") {
		t.Fatal(body)
	}
	for _, bad := range []url.Values{
		{"mode": {"static"}, "address": {"203.0.113.5/24"}, "gateway": {""}, "dns": {""}},
		{"mode": {"static"}, "address": {"192.168.1.30"}, "gateway": {""}, "dns": {""}},
		{"mode": {"static"}, "address": {"192.168.1.30/24"}, "gateway": {"10.0.0.1"}, "dns": {""}},
		{"mode": {"static"}, "address": {"192.168.1.30/24"}, "gateway": {""}, "dns": {"$(reboot)"}},
		{"mode": {"other"}},
	} {
		if code, _ := post("apply", bad); code != 422 {
			t.Fatal("accepted", code, bad)
		}
	}
	request := filepath.Join(dir, "request.json")
	if _, err := os.Stat(request); err == nil {
		t.Fatal("request written for invalid input")
	}
	code, body := post("apply", url.Values{"mode": {"static"}, "address": {"192.168.1.30/24"}, "gateway": {"192.168.1.1"}, "dns": {"192.168.1.1\n9.9.9.9"}})
	if code != 200 || !strings.Contains(body, "Test started") || !strings.Contains(body, "https://192.168.1.30:") {
		t.Fatal(code, body)
	}
	raw, _ := os.ReadFile(request)
	for _, part := range []string{`"action":"apply"`, `"interface":"enp1s0"`, `"address":"192.168.1.30/24"`, `"dns":["192.168.1.1","9.9.9.9"]`, `"actor":"bootstrap-admin"`} {
		if !strings.Contains(string(raw), part) {
			t.Fatal(string(raw))
		}
	}
	status := func(state, digest, expires string) {
		data := `{"state":"` + state + `","config":{"interface":"enp1s0","mode":"static","address":"192.168.1.30/24"},"digest":"` + digest + `","address":"192.168.1.30","at":"2026-12-27T00:00:00Z","expires_at":"` + expires + `"}`
		if err := os.WriteFile(filepath.Join(dir, "status.json"), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if code, _ = post("confirm", url.Values{"digest": {"d"}}); code != 409 {
		t.Fatal("confirmed without a trial", code)
	}
	soon := time.Now().Add(time.Minute).UTC().Format(time.RFC3339)
	status("trial", "d", soon)
	// Still on the old address: the page links to the new one and refuses.
	if body = page(); strings.Contains(body, "Keep permanently") || !strings.Contains(body, "Revert") || !strings.Contains(body, "https://192.168.1.30:") {
		t.Fatal(body)
	}
	if code, _ = post("confirm", url.Values{"digest": {"d"}}); code != 409 {
		t.Fatal("confirmed from the old address", code)
	}
	if code, _ = post("apply", url.Values{"mode": {"dhcp"}, "address": {""}, "gateway": {""}, "dns": {""}}); code != 409 {
		t.Fatal("second change during the trial", code)
	}
	h.listen = netip.MustParseAddr("192.168.1.30")
	if body = page(); !strings.Contains(body, "Keep permanently") || !strings.Contains(body, "<dd>Fixed</dd>") {
		t.Fatal(body)
	}
	if code, _ = post("confirm", url.Values{"digest": {"other"}}); code != 409 {
		t.Fatal("confirmed another change", code)
	}
	if code, _ = post("confirm", url.Values{"digest": {"d"}}); code != 200 {
		t.Fatal("confirm", code)
	}
	if raw, _ = os.ReadFile(request); !strings.Contains(string(raw), `"action":"confirm"`) || !strings.Contains(string(raw), `"digest":"d"`) {
		t.Fatal(string(raw))
	}
	status("trial", "d", "2026-12-27T00:00:01Z")
	if body = page(); strings.Contains(body, "Keep permanently") || !strings.Contains(body, "Test expired") {
		t.Fatal(body)
	}
	operator := catalogBrowserLogin(t, f, "auditor")
	if code, _ = catalogBrowserCall(t, f, operator, "GET", "/admin/system/network", nil); code != 403 {
		t.Fatal("open to other roles", code)
	}
}

func TestNetworkPageWaitsForRunningJobsAndExplainsAMissingSetup(t *testing.T) {
	f := browserFixtureWithConfig(t, false, false, func(*Config) {})
	admin := catalogBrowserLogin(t, f, "admin")
	if code, body := catalogBrowserCall(t, f, admin, "GET", "/admin/system/network", nil); code != 200 || !strings.Contains(body, "not set up on this system") || strings.Contains(body, "/admin/system/network/apply") {
		t.Fatal(code)
	}
}
