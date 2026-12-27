package server

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/journalview"
)

func TestJournalPageShowsPlainTextToAdministratorsOnly(t *testing.T) {
	f := browserFixtureWithConfig(t, false, false, func(c *Config) { c.JournalSocket = "/run/none.sock" })
	var asked []journalview.Request
	next := strings.Repeat("a", 32) + "-1f"
	answer := func() (journalview.Page, error) {
		return journalview.Page{Next: next, Entries: []journalview.Entry{{At: time.Unix(1800000000, 0), Level: 3, Source: "chronyd", Message: `<script>alert(1)</script>`}}}, nil
	}
	f.server.browser.journal = func(_ context.Context, r journalview.Request) (journalview.Page, error) {
		asked = append(asked, r)
		return answer()
	}
	admin := catalogBrowserLogin(t, f, "admin")
	code, body := catalogBrowserCall(t, f, admin, "GET", "/admin/system/journal", nil)
	if code != 200 || strings.Contains(body, "<script>alert") || !strings.Contains(body, "&lt;script&gt;") || !strings.Contains(body, "chronyd") || !strings.Contains(body, "before="+next) {
		t.Fatal(code, body)
	}
	if len(asked) != 1 || asked[0] != (journalview.Request{Service: "all", Level: 4, Hours: 24}) {
		t.Fatal(asked)
	}
	if code, body = catalogBrowserCall(t, f, admin, "GET", "/admin/system/journal?service=storage&level=6&hours=0&before="+next, nil); code != 200 || !strings.Contains(body, `<option value="storage" selected>`) {
		t.Fatal(code)
	}
	if asked[1] != (journalview.Request{Service: "storage", Level: 6, Before: next}) {
		t.Fatal(asked[1])
	}
	for _, bad := range []string{"service=sshd.service", "level=9", "level=x", "hours=-1", "before=--file", "level=3&level=4", "unit=a", "%zz"} {
		if code, _ = catalogBrowserCall(t, f, admin, "GET", "/admin/system/journal?"+bad, nil); code != 400 {
			t.Fatal("accepted", bad, code)
		}
	}
	if code, _ = catalogBrowserCall(t, f, catalogBrowserLogin(t, f, "auditor"), "GET", "/admin/system/journal", nil); code != 403 {
		t.Fatal("open to other roles", code)
	}
	if len(asked) != 2 {
		t.Fatal("refused request reached the reader")
	}
	answer = func() (journalview.Page, error) { return journalview.Page{}, errors.New("private detail") }
	if code, body = catalogBrowserCall(t, f, admin, "GET", "/admin/system/journal", nil); code != 503 || strings.Contains(body, "private detail") {
		t.Fatal(code)
	}
	f.server.browser.journal = nil
	if code, body = catalogBrowserCall(t, f, admin, "GET", "/admin/system/journal", nil); code != 200 || !strings.Contains(body, "not set up") {
		t.Fatal(code)
	}
	if _, err := newJournalReader("relative.sock"); err == nil {
		t.Fatal("relative socket accepted")
	}
}
