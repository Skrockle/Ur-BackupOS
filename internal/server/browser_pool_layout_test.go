package server

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"ur-backupos/internal/storageprov"
)

func layoutDisks(n int, size uint64) (disks []map[string]any, serials []string) {
	for i := range n {
		serial := fmt.Sprintf("LAB%05d", i)
		disks = append(disks, poolTestDisk(serial, map[string]any{"size": size}))
		serials = append(serials, serial)
	}
	return disks, serials
}

func layoutCall(t *testing.T, f *browserFixture, s catalogBrowserSession, values url.Values) (int, string) {
	t.Helper()
	values.Set("csrf", s.csrf)
	return catalogBrowserCall(t, f, s, "POST", poolLayoutPath, values)
}

var layoutLevel = regexp.MustCompile(`<b>EC:(\d+)</b> <span>([\d+]+)</span>( <small>Recommended</small>)?</span><span class="level-space"><span class="sr-only">Usable, at most </span><b>([^<]+)</b> <small>(\d+) %`)

func layoutLevels(body string) string {
	var out []string
	for _, m := range layoutLevel.FindAllStringSubmatch(body, -1) {
		mark := ""
		if m[3] != "" {
			mark = "*"
		}
		out = append(out, fmt.Sprintf("EC:%s%s %s %s %s", m[1], mark, m[2], m[4], m[5]))
	}
	return strings.Join(out, ", ")
}

// The figures of every level come with the page, with the script and without.
func TestPoolLayoutShowsEveryLevelAndPlans(t *testing.T) {
	f := liveBrowserFixture(t)
	admin := catalogBrowserLogin(t, f, "admin")
	const tb = 1_000_000_000_000
	disks, serials := layoutDisks(24, 16*tb)
	f.server.browser.diskObserver = fakeLsblk{lsblkJSON(t, disks...)}

	code, body := catalogBrowserCall(t, f, admin, "GET", poolLayoutPath, nil)
	if code != 200 || strings.Count(body, `name="serial"`) != 24 || strings.Contains(body, " checked") || layoutLevels(body) != "" || strings.Contains(body, "data-plan") {
		t.Fatal("first view", code, layoutLevels(body))
	}
	// Eight disks: one group, every level, no choice of width.
	want := "EC:1 7+1 112.0 TB 88, EC:2* 6+2 96.0 TB 75, EC:3 5+3 80.0 TB 62, EC:4 4+4 64.0 TB 50"
	code, body = layoutCall(t, f, admin, url.Values{"serial": serials[:8], "live": {"1"}})
	if code != 200 || layoutLevels(body) != want || strings.Contains(body, "layout-width") || !strings.Contains(body, "96.0 TB usable") || !strings.Contains(body, "at most 3 disks per group") || strings.Contains(body, "<html") || strings.Contains(body, "name=\"serial\"") {
		t.Fatal("live part", code, layoutLevels(body), body)
	}
	if code, body = layoutCall(t, f, admin, url.Values{"serial": serials[:8]}); code != 200 || layoutLevels(body) != want || strings.Count(body, `<th scope="row">`) != 8 || strings.Contains(body, "Execute") {
		t.Fatal("plan without script", code)
	}
	plan, err := storageprov.PlanPool(observed(t, f), poolTargets(serials[:8]), storageprov.Shape{})
	if err != nil || !strings.Contains(body, plan.Digest) {
		t.Fatal("digest", err)
	}
	// 24 disks: two groups, another width, warnings.
	_, body = layoutCall(t, f, admin, url.Values{"serial": serials, "live": {"1"}})
	if got := layoutLevels(body); !strings.HasPrefix(got, "EC:1 11+1 352.0 TB 92, EC:2 10+2 320.0 TB 83, EC:3* 9+3 288.0 TB 75") || !strings.Contains(body, "Automatic: 12 · 2 groups") || !strings.Contains(body, "two disks of the same group fail") {
		t.Fatal(got)
	}
	_, body = layoutCall(t, f, admin, url.Values{"serial": serials, "width": {"8"}, "parity": {"3"}, "default": {"2"}})
	if !strings.Contains(body, `value="8" selected`) || !strings.Contains(body, "240.0 TB usable") || strings.Count(body, "<details><summary><h3>Group") != 3 || !strings.Contains(body, "s16 to s23") {
		t.Fatal("chosen width and level", layoutLevels(body))
	}
	// An untouched preselection follows the disks, a chosen level stays, and
	// one that no longer fits gives way.
	for _, c := range []struct{ parity, preselected, usable string }{{"2", "2", "288.0"}, {"2", "3", "320.0"}, {"8", "3", "288.0"}} {
		if _, body = layoutCall(t, f, admin, url.Values{"serial": serials, "parity": {c.parity}, "default": {c.preselected}, "live": {"1"}}); !strings.Contains(body, c.usable+" TB usable") {
			t.Error(c)
		}
	}
	if _, body = layoutCall(t, f, admin, url.Values{"serial": serials[:2]}); layoutLevels(body) != "" || strings.Contains(body, "data-plan") || !strings.Contains(body, `role="alert"`) {
		t.Fatal("two disks planned")
	}
}

func observed(t *testing.T, f *browserFixture) []storageprov.Device {
	t.Helper()
	devices, err := storageprov.Observe(context.Background(), f.server.browser.diskObserver)
	if err != nil {
		t.Fatal(err)
	}
	return devices
}

func poolTargets(serials []string) (targets []storageprov.Target) {
	for i, s := range serials {
		targets = append(targets, storageprov.Target{Slot: fmt.Sprintf("s%d", i), Serial: s})
	}
	return targets
}

// Mixed sizes: grouped by size, the largest disk is the reserve, unused space
// is named. Disks that are not free are never offered or planned.
func TestPoolLayoutMixedAndUnusableDisks(t *testing.T) {
	f := liveBrowserFixture(t)
	admin := catalogBrowserLogin(t, f, "admin")
	const tb = 1_000_000_000_000
	disks, serials := layoutDisks(17, 16*tb)
	disks[2]["size"], disks[5]["size"] = uint64(18*tb), uint64(18*tb+4096)
	bad := []map[string]any{
		poolTestDisk("SYSTEM0001", map[string]any{"children": []map[string]any{{"name": "sda1", "type": "part", "mountpoints": []string{"/"}}}}),
		poolTestDisk("PARTED0001", map[string]any{"pttype": "gpt"}),
		poolTestDisk("OLDLUKS001", map[string]any{"fstype": "crypto_LUKS", "uuid": "0a1b2c3d-0000-4000-8000-0123456789ab"}),
		poolTestDisk("TWICE00001", nil), poolTestDisk("TWICE00001", map[string]any{"name": "sdother"}),
		poolTestDisk("READONLY01", map[string]any{"ro": true}), poolTestDisk("bad serial<", nil),
	}
	f.server.browser.diskObserver = fakeLsblk{lsblkJSON(t, append(disks, bad...)...)}
	_, body := catalogBrowserCall(t, f, admin, "GET", poolLayoutPath, nil)
	if strings.Count(body, `name="serial"`) != 17 || strings.Count(body, "data-disk-size>") != 2 || strings.Index(body, "18.0 TB") > strings.Index(body, "16.0 TB") || !strings.Contains(body, "Not usable") || strings.Contains(body, "bad serial<") {
		t.Fatal("list")
	}
	_, body = layoutCall(t, f, admin, url.Values{"serial": serials})
	reserve := body[strings.LastIndex(body, "<h3>Reserve</h3>"):]
	if !strings.Contains(reserve, serials[5]) || strings.Contains(reserve, serials[2]) || !strings.Contains(body, "2.0 TB, because the smallest disk") || !strings.Contains(body, "192.0 TB usable") {
		t.Fatal("reserve or unused space")
	}
	for _, serial := range []string{"SYSTEM0001", "PARTED0001", "OLDLUKS001", "TWICE00001", "READONLY01", "NOTTHERE01"} {
		if _, body := layoutCall(t, f, admin, url.Values{"serial": append([]string{serial}, serials[:7]...)}); strings.Contains(body, "data-plan") || !strings.Contains(body, "no longer available") {
			t.Error("planned with", serial)
		}
	}
}

func TestPoolLayoutPermissionsAndLimits(t *testing.T) {
	f := liveBrowserFixture(t)
	admin := catalogBrowserLogin(t, f, "admin")
	disks, serials := layoutDisks(storageprov.MaxPoolDisks, 1e12)
	for i := range disks { // the longest serial number the console accepts
		serials[i] = fmt.Sprintf("%060d%04d", 0, i)
		disks[i]["serial"] = serials[i]
	}
	f.server.browser.diskObserver = fakeLsblk{lsblkJSON(t, disks...)}
	for _, name := range []string{"operator", "auditor"} {
		s := catalogBrowserLogin(t, f, name)
		if code, _ := catalogBrowserCall(t, f, s, "GET", poolLayoutPath, nil); code != 403 {
			t.Error(name, code)
		}
		if code, body := layoutCall(t, f, s, url.Values{"serial": serials[:8], "live": {"1"}}); code != 403 || layoutLevels(body) != "" {
			t.Error(name, code)
		}
	}
	if code, body := layoutCall(t, f, admin, url.Values{"serial": serials}); code != 200 || !strings.Contains(body, "64 groups of 16 disks") || !strings.Contains(body, "data-plan") {
		t.Error("largest selection", code)
	}
	for name, values := range map[string]url.Values{
		"too many":      {"serial": append([]string{"ONEMORE"}, serials...)},
		"parity":        {"serial": serials[:8], "parity": {"-1"}},
		"parity text":   {"serial": serials[:8], "parity": {"02"}},
		"width":         {"serial": serials[:8], "width": {"9999"}},
		"two parities":  {"serial": serials[:8], "parity": {"1", "2"}},
		"unknown field": {"serial": serials[:8], "usable": {"1"}},
	} {
		if code, _ := layoutCall(t, f, admin, values); code != 400 {
			t.Error(name, code)
		}
	}
	if code, _ := catalogBrowserCall(t, f, admin, "POST", poolLayoutPath, url.Values{"csrf": {"bad"}, "serial": serials[:8], "live": {"1"}}); code != 403 {
		t.Error("bad token", code)
	}
	// Only this page may ask the server from its script.
	policy := func(path string) string {
		r, _ := http.NewRequest("GET", f.URL+path, nil)
		for _, c := range admin.cookies {
			r.AddCookie(c)
		}
		res, err := admin.client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.Header.Get("Content-Security-Policy")
	}
	if policy(poolLayoutPath) != browserPolicy+"; connect-src 'self'" || policy("/admin/storage/pool") != browserPolicy {
		t.Error("content policy")
	}
}

type lsblkFile string

func (p lsblkFile) Run(context.Context, []byte, string, ...string) ([]byte, error) {
	return os.ReadFile(string(p))
}

// Serves the page for tools/browser-pool-layout-check.cjs, which writes the
// synthetic disks to <manifest>.disks.
func TestBrowserPoolLayoutLiveFixture(t *testing.T) {
	manifest := os.Getenv("URBACKUPOS_BROWSER_LAYOUT_FIXTURE")
	if manifest == "" {
		t.Skip("explicit browser fixture not selected")
	}
	if !filepath.IsAbs(manifest) {
		t.Fatal("absolute manifest path required")
	}
	f := liveBrowserFixture(t)
	f.server.browser.diskObserver = lsblkFile(manifest + ".disks")
	writeLiveBrowserFixture(t, f, manifest)
}
