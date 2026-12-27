package server

import (
	"context"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/journalview"
)

func TestDiagnosticsFilterTakesNamesAndPathsOut(t *testing.T) {
	f := newDiagnosticsFilter([]string{"laptop-anna", "pc", "", "anna"})
	for message, want := range map[string]string{
		"open /home/anna/Steuer 2025/Bescheid März.pdf: permission denied": "open <path>: permission denied",
		`cannot read "Meine Fotos/Urlaub"`:                                 "cannot read <text>",
		"cannot read Bescheid.pdf now":                                     "cannot read <file> now",
		`C:\Users\Anna\geheim.docx, skipped`:                               "<path>, skipped",
		"backup of laptop-anna failed":                                     "backup of <name> failed",
		"bucket ubos-laptop-anna-3f2 is gone":                              "bucket <value> is gone",
		"bucket laptop-anna-3f2 is gone":                                   "bucket <name> is gone",
		"open /srv/anna@home.example.org/Steuer 2025 failed":               "open <path>",
		"PC pc lost, spc stays":                                            "<name> <name> lost, spc stays",
		"password=hunter2 rejected":                                        "password=<secret> rejected",
		"Authorization: Bearer abcdefghijklmnopqrst":                       "Authorization: <secret>",
		"key AGE-SECRET-KEY-1QQQQQQ found":                                 "key <secret> found",
		"no route to 192.168.1.20:9300 or fe80::1ff:fe23:4567:890a":        "no route to <address> or <address>",
		"peer 52:54:00:12:34:56 said hello to anna@example.org":            "peer <address> said hello to <address>",
		"get https://intern.example.org/a?b=c failed":                      "get <address> failed",
		"id 0123456789abcdef0123456789abcdef unknown":                      "id <value> unknown",
		"Failed to start urbackupos-pool-open.service.":                    "Failed to start urbackupos-pool-open.service.",
		"XFS (dm-3): Ending clean mount":                                   "XFS (dm-3): Ending clean mount",
		"evil anna.service":                                                "evil <name>",
	} {
		if got := f.clean(message); got != want {
			t.Errorf("%q\n got %q\nwant %q", message, got, want)
		}
	}
}

func TestDiagnosticsAreShownBeforeTheDownload(t *testing.T) {
	f, _ := powerFixture(t)
	ui := f.server.browser
	ui.services = syntheticServices
	attachSyntheticCertificates(t, f)
	pages := 0
	ui.journal = func(_ context.Context, r journalview.Request) (journalview.Page, error) {
		if pages++; r.Level != 4 || r.Hours != diagnosticsHours {
			t.Fatal(r)
		}
		page := journalview.Page{Next: strings.Repeat("a", 32) + "-1f"}
		for range journalview.PageSize {
			page.Entries = append(page.Entries, journalview.Entry{At: time.Unix(1800000000, 0), Level: 3, Source: "urbackupos-server", Message: "alpha: open /srv/geheim/plan.txt <script>"})
		}
		return page, nil
	}
	admin := catalogBrowserLogin(t, f, "admin")
	code, body := catalogBrowserCall(t, f, admin, "GET", diagnosticsPath, nil)
	if code != 200 || pages != 0 || strings.Contains(body, "/download") {
		t.Fatal(code, pages)
	}
	code, body = catalogBrowserCall(t, f, admin, "POST", diagnosticsPath+"/create", url.Values{"csrf": {admin.csrf}})
	if code != 200 || strings.Contains(body, "geheim") || strings.Contains(body, "<script>\"") || !strings.Contains(body, "journal_more") {
		t.Fatal(code, body)
	}
	if pages != diagnosticsMessages/journalview.PageSize {
		t.Fatal("pages", pages)
	}
	id := regexp.MustCompile(`download\?id=([0-9a-f]{32})`).FindStringSubmatch(body)
	if id == nil {
		t.Fatal(body)
	}
	code, file := catalogBrowserCall(t, f, admin, "GET", diagnosticsPath+"/download?id="+id[1], nil)
	if code != 200 || !strings.Contains(file, `"unit": "rustfs.service"`) || !strings.Contains(file, `"name": "issuer"`) || strings.Contains(file, "alpha") || strings.Contains(file, "bootstrap-admin") {
		t.Fatal(code, file)
	}
	if string(ui.diagnostics.data) != file {
		t.Fatal("not the bytes that were shown")
	}
	if code, _ = catalogBrowserCall(t, f, admin, "GET", diagnosticsPath+"/download?id="+strings.Repeat("0", 32), nil); code != 404 {
		t.Fatal("other package", code)
	}
	if _, _, ok := ui.diagnostics.take(id[1], time.Now().Add(diagnosticsKeep+time.Minute)); ok || ui.diagnostics.data != nil {
		t.Fatal("kept too long")
	}
	if _, audit := catalogBrowserCall(t, f, admin, "GET", "/admin/audit", nil); !strings.Contains(audit, "Diagnostics package downloaded") {
		t.Fatal("download not recorded")
	}
	auditor := catalogBrowserLogin(t, f, "auditor")
	if code, _ = catalogBrowserCall(t, f, auditor, "GET", diagnosticsPath, nil); code != 403 {
		t.Fatal("open to other roles", code)
	}
}
