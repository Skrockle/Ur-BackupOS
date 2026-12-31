package server

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func navSummary(v browserView) string {
	var out []string
	for _, area := range v.Nav() {
		line := fmt.Sprintf("%s=%s%s", area.Key, area.Href, area.Current)
		for _, p := range area.Pages {
			line += fmt.Sprintf(" %s%s", p.Href, p.Current)
		}
		for _, p := range area.Group.Pages {
			line += fmt.Sprintf(" >%s%s", p.Href, p.Current)
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

func TestBrowserNavShowsOnlyPermittedPagesAndMarksBothLevels(t *testing.T) {
	admin := browserView{Language: "de", Section: "storage", Pool: &browserPoolView{}, CanManage: true, CanStorage: true, CanConnect: true, CanAudit: true, CanRestore: true}
	want := strings.Join([]string{
		"overview=/admin/overview /admin/overview /admin/activity /admin/jobs",
		"machines=/admin/sources /admin/sources /admin/plans /admin/pools /admin/agents/setup",
		"storage=/admin/storagetrue /admin/storage /admin/storage/poolpage /admin/targets",
		"restore=/admin/restores/new",
		"system=/admin/system /admin/system /admin/system/network /admin/system/host /admin/identities",
	}, "\n")
	if got := navSummary(admin); got != want {
		t.Fatalf("administrator navigation:\n%s\nwant:\n%s", got, want)
	}
	admin.Section, admin.Pool = "firewall", nil
	if got := navSummary(admin); !strings.HasSuffix(got, "system=/admin/systemtrue /admin/system /admin/system/networktrue /admin/system/host /admin/identities >/admin/system/network >/admin/setup/firewallpage >/admin/system/certificates") {
		t.Fatalf("open group:\n%s", got)
	}
	auditor := browserView{Language: "de", Section: "audit", CanAudit: true}
	if got := navSummary(auditor); !strings.HasSuffix(got, "system=/admin/vaulttrue /admin/vault /admin/auditpage") {
		t.Fatalf("one group is no choice:\n%s", got)
	}
	found := map[string]string{}
	admin.CSRF = "x"
	for _, item := range admin.Find() {
		found[item.Href] = item.Kind
	}
	if len(found) != 27 || found["/admin/system/power"] != "System · Gerät" || found["/admin/overview"] != "Seite" || found["/admin/restores/new"] != "Seite" {
		t.Fatal("search misses a page of a group", len(found), found)
	}
	admin.CSRF = ""
	operator := browserView{Language: "de", Section: "vault"}
	want = strings.Join([]string{
		"overview=/admin/overview /admin/overview /admin/activity /admin/jobs",
		"machines=/admin/sources /admin/sources /admin/plans",
		"storage=/admin/targets",
		"restore=/admin/restores/new",
		"system=/admin/vaultpage",
	}, "\n")
	if got := navSummary(operator); got != want {
		t.Fatalf("restricted navigation:\n%s\nwant:\n%s", got, want)
	}
	for section, want := range map[string]string{"overview": "overview", "sources": "machines", "plans": "machines", "pools": "machines", "jobs": "overview", "activity": "overview", "agents": "machines", "storage": "storage", "targets": "storage", "restores": "restore", "system": "system", "network": "system", "firewall": "system", "host": "system", "services": "system", "power": "system", "certificates": "system", "journal": "system", "diagnostics": "system", "energy": "system", "identities": "system", "vault": "system", "audit": "system"} {
		admin.Section, admin.Pool = section, nil
		current := ""
		for _, area := range admin.Nav() {
			if area.Current != "" {
				current += area.Key
			}
		}
		if current != want {
			t.Errorf("section %s: current area %q, want %q", section, current, want)
		}
	}
	admin.Login = true
	if admin.Nav() != nil {
		t.Fatal("navigation before login")
	}
}

func TestBrowserFontIsLocalAndCacheable(t *testing.T) {
	if !browserAsset("/admin/archivo.woff2") || browserAsset("/admin/other.woff2") {
		t.Fatal("asset allowlist")
	}
	w := &headerRecorder{header: http.Header{}}
	r, _ := http.NewRequest("GET", "/admin/archivo.woff2", nil)
	if !serveBrowserAsset(w, r) || w.header.Get("Content-Type") != "font/woff2" || !strings.HasPrefix(string(w.body), "wOF2") || !strings.Contains(w.header.Get("Cache-Control"), "max-age") {
		t.Fatal("font delivery", w.header)
	}
	w = &headerRecorder{header: http.Header{}}
	r, _ = http.NewRequest("GET", "/admin/app.css", nil)
	if !serveBrowserAsset(w, r) || w.header.Get("Cache-Control") != "" {
		t.Fatal("other assets must keep the server default no-store")
	}
	for _, external := range []string{"http://", "https://", "@import"} {
		if strings.Contains(string(w.body), external) {
			t.Fatal("external reference in stylesheet", external)
		}
	}
	browserHeaders(w)
	if csp := w.header.Get("Content-Security-Policy"); csp != "default-src 'none'; style-src 'self'; script-src 'self'; connect-src 'self'; font-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'" {
		t.Fatal("content security policy", csp)
	}
}

type headerRecorder struct {
	header http.Header
	body   []byte
}

func (h *headerRecorder) Header() http.Header { return h.header }
func (h *headerRecorder) Write(b []byte) (int, error) {
	h.body = append(h.body, b...)
	return len(b), nil
}
func (h *headerRecorder) WriteHeader(int) {}
