package server

import (
	"context"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	native "ur-backupos/internal/restic"
	"ur-backupos/internal/state"
)

// Synthetic UI projection, not a native catalog/restore qualification. The real
// Store/session/mTLS owner still checks every request and revocation.
type browserCatalogProbe struct {
	ownedJobAdapter
	store *state.Store
	mode  atomic.Int32
}

func (p *browserCatalogProbe) CatalogResult(ctx context.Context, c state.VaultCaller, id string, directory *string, offset int) (native.CatalogView, error) {
	request, err := p.store.CatalogRequest(ctx, c, id)
	if err != nil {
		return native.CatalogView{}, native.ErrUnavailable
	}
	now := time.Now().UTC()
	expires := now.Add(time.Hour)
	out := native.CatalogView{ID: id, PointJobID: request.PointJobID, DestinationID: request.DestinationID, Requested: request.Created, PointTime: &now, Completed: &now, Expires: &expires, Status: "available"}
	switch p.mode.Load() {
	case 1:
		out.Status = "queued"
		return out, nil
	case 2:
		out.Status = "expired"
		return out, nil
	case 3:
		out.Status = "failed"
		return out, nil
	case 4:
		out.Status = "unavailable"
		return out, nil
	}
	if directory == nil {
		return out, nil
	}
	page := native.RestoreDirectoryPage{Directory: *directory, Offset: offset, PreviousOffset: -1, NextOffset: -1, Entries: []native.RestoreDirectoryEntry{}}
	entry := func(name, kind string) native.RestoreDirectoryEntry {
		return native.RestoreDirectoryEntry{Name: name, Path: name, Type: kind, Size: 123, Modified: now, Selectable: true}
	}
	switch *directory {
	case ".":
		page.Total = 28
		switch offset {
		case 0:
			page.NextOffset = 25
			page.Entries = append(page.Entries, entry("docs", "dir"), entry("empty", "dir"), entry("link", "symlink"))
			for i := 0; i < 21; i++ {
				page.Entries = append(page.Entries, entry(fmt.Sprintf("file-%02d", i), "file"))
			}
			bad := entry("bad\\name", "file")
			bad.Selectable = false
			page.Entries = append(page.Entries, bad)
		case 25:
			page.PreviousOffset = 0
			page.Entries = []native.RestoreDirectoryEntry{entry("Aufträge", "file"), entry("<unsafe>.txt", "file"), entry("last", "file")}
		default:
			return out, native.ErrProtocol
		}
	case "docs":
		if offset != 0 {
			return out, native.ErrProtocol
		}
		page.Parent = "."
		page.Total = 1
		e := entry("docs/report.txt", "file")
		e.Name = "report.txt"
		page.Entries = append(page.Entries, e)
	case "empty":
		if offset != 0 {
			return out, native.ErrProtocol
		}
		page.Parent = "."
	default:
		return out, native.ErrUnavailable
	}
	out.Directory = &page
	return out, nil
}

type catalogBrowserSession struct {
	client  *http.Client
	cookies []*http.Cookie
	csrf    string
}

func catalogBrowserLogin(t *testing.T, f *browserFixture, name string) catalogBrowserSession {
	t.Helper()
	client := f.client(t, name)
	r, _ := http.NewRequest("POST", f.URL+"/admin/login", nil)
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", f.URL)
	res, err := client.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 303 {
		t.Fatal("login", res.StatusCode)
	}
	s := catalogBrowserSession{client: client, cookies: res.Cookies()}
	for _, cookie := range s.cookies {
		if cookie.Name == csrfCookieName {
			s.csrf = cookie.Value
		}
	}
	return s
}
func catalogBrowserCall(t *testing.T, f *browserFixture, s catalogBrowserSession, method, path string, values url.Values) (int, string) {
	t.Helper()
	r, _ := http.NewRequest(method, f.URL+path, strings.NewReader(values.Encode()))
	if method == "POST" {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", f.URL)
	}
	for _, c := range s.cookies {
		r.AddCookie(c)
	}
	r.Header.Set("Accept-Language", "en")
	res, err := s.client.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(res.Body)
	res.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if res.Header.Get("Cache-Control") != "no-store" {
		t.Fatal("cacheable catalog")
	}
	return res.StatusCode, string(raw)
}
func TestBrowserCatalogScopedSelectionAndRetry(t *testing.T) {
	f := browserFixtureWithCapabilities(t, true, true)
	operator := catalogBrowserLogin(t, f, "operator")
	auditor := catalogBrowserLogin(t, f, "auditor")
	code, body := catalogBrowserCall(t, f, operator, "GET", "/admin/restores/new", nil)
	if code != 200 || !strings.Contains(body, "Load file catalog") {
		t.Fatal("catalog entry unavailable", code)
	}
	match := regexp.MustCompile(`name="id" value="([^"]+)"`).FindStringSubmatch(body)
	if len(match) != 2 {
		t.Fatal("draft missing")
	}
	id := html.UnescapeString(match[1])
	catalog := "catalog-" + strings.TrimPrefix(id, "restore-")
	values := url.Values{"id": {id}, "point": {"alpha"}, "destination": {"restore-volume"}, "paths": {""}, "csrf": {operator.csrf}}
	count := func(want int) {
		inv, e := f.server.state.Inventory(context.Background())
		if e != nil || len(inv) != want {
			t.Fatal("unexpected work", len(inv), want, e)
		}
	}
	count(2)
	values.Set("paths", "../escape")
	if code, body = catalogBrowserCall(t, f, operator, "POST", "/admin/restores/catalog/load", values); code != 422 || !strings.Contains(body, "../escape</textarea>") || !strings.Contains(body, id) {
		t.Fatal("catalog lost invalid manual draft", code)
	}
	values.Set("paths", "")
	for _, key := range []string{"point", "destination"} {
		old := values.Get(key)
		values.Set(key, "hidden")
		if code, _ = catalogBrowserCall(t, f, operator, "POST", "/admin/restores/catalog/load", values); code != 409 {
			t.Fatal("foreign catalog binding", code)
		}
		values.Set(key, old)
	}
	count(2)
	for range 2 {
		code, body = catalogBrowserCall(t, f, operator, "POST", "/admin/restores/catalog/load", values)
		if code != 200 || !strings.Contains(body, "File catalog") || !strings.Contains(body, "docs") {
			t.Fatal("catalog load/retry", code)
		}
	}
	count(3)
	values.Set("catalog", catalog)
	values.Set("directory", ".")
	values.Set("at", "0")
	call := func(want int, contains string) {
		t.Helper()
		code, body = catalogBrowserCall(t, f, operator, "POST", "/admin/restores/catalog/browse", values)
		if code != want || !strings.Contains(body, contains) {
			t.Fatal("browse", code, want, contains)
		}
	}
	values.Set("add", "docs")
	call(200, "<code>docs</code>")
	values.Del("add")
	values.Set("paths", "docs")
	values.Set("open", "docs")
	call(200, "report.txt")
	values.Del("open")
	values.Set("directory", "docs")
	values.Set("add", "docs/report.txt")
	call(200, `name="paths" value="docs"`)
	values.Del("add")
	values.Set("open", ".")
	call(200, "bad\\name")
	values.Del("open")
	values.Set("directory", ".")
	values.Set("page", "25")
	call(200, "&lt;unsafe&gt;.txt")
	values.Del("page")
	values.Set("at", "25")
	values.Set("add", "<unsafe>.txt")
	call(200, "<code>&lt;unsafe&gt;.txt</code>")
	values.Del("add")
	values.Set("paths", "<unsafe>.txt\ndocs")
	values.Set("remove", "docs")
	call(200, `name="paths" value="&lt;unsafe&gt;.txt"`)
	values.Del("remove")
	values.Set("paths", "<unsafe>.txt")
	values.Set("use", "1")
	call(200, "&lt;unsafe&gt;.txt</textarea>")
	values.Del("use")
	count(3)
	// No restore is created by browsing, selection or returning to preparation.
	for _, bad := range []struct {
		key, value string
		want       int
	}{{"page", "-1", 400}, {"page", "1", 400}, {"at", "-1", 400}, {"open", "../escape", 400}, {"open", "link", 400}, {"add", "bad\\name", 400}, {"add", "not-on-page", 400}, {"catalog", "foreign", 404}, {"destination", "foreign", 404}, {"csrf", "wrong", 403}} {
		old, exists := values[bad.key]
		values.Set(bad.key, bad.value)
		call(bad.want, "<html")
		if exists {
			values[bad.key] = old
		} else {
			values.Del(bad.key)
		}
	}
	values.Set("open", ".")
	values.Set("add", "last")
	call(400, "<html")
	values.Del("open")
	values.Del("add")
	values.Set("page", "0")
	values["page"] = append(values["page"], "25")
	call(400, "<html")
	values.Del("page")
	values.Set("at", "0")
	values.Set("open", "link")
	call(400, "<html")
	values.Set("open", "empty")
	call(200, "This directory is empty.")
	values.Del("open")
	if code, _ = catalogBrowserCall(t, f, auditor, "POST", "/admin/restores/catalog/load", url.Values{"csrf": {auditor.csrf}, "id": {id}, "point": {"alpha"}, "destination": {"restore-volume"}}); code != 403 {
		t.Fatal("auditor", code)
	}
	probe := f.server.browser.jobs.adapter.(*browserCatalogProbe)
	for mode, want := range map[int32]string{1: "Queued", 2: "The file catalog has expired.", 3: "The file catalog could not be loaded.", 4: "The file catalog could not be loaded."} {
		probe.mode.Store(mode)
		call(200, want)
		values.Set("add", "docs")
		call(409, want)
		values.Del("add")
		values.Set("use", "1")
		call(409, want)
		values.Del("use")
	}
	probe.mode.Store(0)
	if err := f.server.state.RevokeIdentity(context.Background(), "operator", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	call(401, "")
	count(3)
}
