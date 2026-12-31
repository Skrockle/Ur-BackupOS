package server

import (
	"context"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/state"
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
		data := `{"actor":"bootstrap-admin","state":"` + state + `","config":{"interface":"enp1s0","mode":"static","address":"192.168.1.30/24"},"digest":"` + digest + `","address":"192.168.1.30","at":"2026-12-27T00:00:00Z","expires_at":"` + expires + `"}`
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
	if code, _ = post("confirm", url.Values{"digest": {"d"}}); code != 303 {
		t.Fatal("confirm", code)
	}
	if body = page(); !strings.Contains(body, "Being applied") || strings.Contains(body, "Keep permanently") || strings.Contains(body, "/network/apply") {
		t.Fatal("no progress", body)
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

func TestNetworkChangesAreRecordedWithTheirOutcomeOrNotMade(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	f := browserFixtureWithConfig(t, false, false, func(c *Config) { c.NetworkSpoolDir = dir })
	b := f.server.browser
	b.network.current = func(netip.Addr) (string, netip.Prefix, error) {
		return "enp1s0", netip.MustParsePrefix("192.168.1.20/24"), nil
	}
	admin := catalogBrowserLogin(t, f, "admin")
	apply := url.Values{"csrf": {admin.csrf}, "mode": {"static"}, "address": {"192.168.1.30/24"}, "gateway": {""}, "dns": {""}}
	if code, _ := catalogBrowserCall(t, f, admin, "POST", "/admin/system/network/apply", apply); code != 200 {
		t.Fatal(code)
	}
	report := func(state string, at time.Time, more string) {
		data := `{"actor":"bootstrap-admin","state":"` + state + `","config":{"interface":"enp1s0","mode":"static","address":"192.168.1.30/24"},"digest":"d","at":"` + at.UTC().Format(time.RFC3339Nano) + `"` + more + `}`
		if err := os.WriteFile(filepath.Join(dir, "status.json"), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	audit := func() string {
		_, body := catalogBrowserCall(t, f, admin, "GET", "/admin/audit", nil)
		return body
	}
	look := func() string {
		ctx, stop := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { defer close(done); b.watchSystem(ctx, b.systemReporters(), time.Millisecond) }()
		time.Sleep(50 * time.Millisecond)
		stop()
		<-done
		return audit()
	}
	now := time.Now()
	report("trial", now, `,"expires_at":"`+now.Add(time.Minute).UTC().Format(time.RFC3339)+`"`)
	if body := look(); !strings.Contains(body, "Network: try") || !strings.Contains(body, "192.168.1.30/24") || strings.Contains(body, "System change finished") {
		t.Fatal(body)
	}
	report("trial", now, `,"expires_at":"`+now.Add(-time.Second).UTC().Format(time.RFC3339)+`"`)
	if body := look(); strings.Count(body, "Network: not confirmed, the old setting applies") != 1 {
		t.Fatal(body)
	}
	report("saved", now, "")
	look() // a second server start sees the same report
	if body := look(); strings.Count(body, "Network: permanently active") != 1 {
		t.Fatal(body)
	}
	// Without a record there is no change.
	request := filepath.Join(dir, "request.json")
	if err := os.Remove(request); err != nil {
		t.Fatal(err)
	}
	report("saved", now, "")
	if err := f.server.state.Close(); err != nil {
		t.Fatal(err)
	}
	v := browserView{Language: "de"}
	r := httptest.NewRequest("POST", "/admin/system/network/apply", nil)
	r.PostForm = apply
	if code := b.networkApply(r, state.LocalVaultCaller(), &v, &browserNetworkView{Interface: "enp1s0"}, networkStatus{}); code != 503 {
		t.Fatal("change without a record", code)
	}
	if _, err := os.Stat(request); err == nil {
		t.Fatal("request written without a record")
	}
}
