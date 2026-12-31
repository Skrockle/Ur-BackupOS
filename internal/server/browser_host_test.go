package server

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHostPageSetsNameAndZoneAndShowsTheClock(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	f := browserFixtureWithConfig(t, false, false, func(c *Config) { c.HostSpoolDir = dir })
	clock := clockState{}
	f.server.browser.hostSetup.clock = func() (clockState, bool) { return clock, true }
	admin := catalogBrowserLogin(t, f, "admin")
	page := func(path string) string {
		code, body := catalogBrowserCall(t, f, admin, "GET", path, nil)
		if code != 200 {
			t.Fatal(path, code)
		}
		return body
	}
	apply := func(name, zone, servers string) (int, string) {
		return catalogBrowserCall(t, f, admin, "POST", "/admin/system/host/apply", url.Values{"csrf": {admin.csrf}, "name": {name}, "zone": {zone}, "servers": {servers}})
	}
	if body := page("/admin/system/host"); !strings.Contains(body, "Not synchronised") || !strings.Contains(body, "Times in UTC") {
		t.Fatal(body)
	}
	if !strings.Contains(page("/admin/overview"), "Not synchronised") {
		t.Fatal("a wrong clock is not an open point")
	}
	clock = clockState{Synchronized: true, MaxError: 12 * time.Millisecond}
	if strings.Contains(page("/admin/overview"), "ynchronised") || !strings.Contains(page("/admin/system/host"), "13 ms") {
		t.Fatal("synchronised clock")
	}
	request := filepath.Join(dir, "request.json")
	for _, bad := range [][3]string{{"--static", "UTC", ""}, {"a", "../x", ""}, {"a", "UTC", "127.0.0.1"}} {
		if code, _ := apply(bad[0], bad[1], bad[2]); code != 422 {
			t.Fatal("accepted", bad)
		}
	}
	if _, err := os.Stat(request); err == nil {
		t.Fatal("request written for refused input")
	}
	if code, body := apply("Backup-01", "Europe/Berlin", "192.168.1.1\nptb.example"); code != 303 || body != "" {
		t.Fatal(code)
	}
	if body := page("/admin/system/host"); !strings.Contains(body, "Being applied") || !strings.Contains(body, `value="backup-01"`) || !strings.Contains(body, "data-live-busy") {
		t.Fatal("no progress", body)
	}
	raw, _ := os.ReadFile(request)
	if !strings.Contains(string(raw), `"setup":{"name":"backup-01","zone":"Europe/Berlin","servers":["192.168.1.1","ptb.example"]}`) {
		t.Fatal(string(raw))
	}
	status := `{"actor":"bootstrap-admin","state":"saved","setup":{"name":"backup-01","zone":"Asia/Tokyo"},"at":"` + time.Now().UTC().Format(time.RFC3339) + `"}`
	if err := os.WriteFile(filepath.Join(dir, "status.json"), []byte(status), 0o644); err != nil {
		t.Fatal(err)
	}
	if body := page("/admin/system/host"); !strings.Contains(body, " JST<") || !strings.Contains(body, "Times in Asia/Tokyo") || !strings.Contains(body, `<option value="Asia/Tokyo" selected>`) {
		t.Fatal("zone not used")
	} else if !strings.Contains(body, "Applied: ") || strings.Contains(body, "Being applied") {
		t.Fatal("no result")
	}
	waitFor(t, "the outcome", func() bool { return strings.Contains(page("/admin/audit"), "Name and time: applied") })
	if code, _ := catalogBrowserCall(t, f, catalogBrowserLogin(t, f, "auditor"), "GET", "/admin/system/host", nil); code != 403 {
		t.Fatal("open to other roles", code)
	}
}
