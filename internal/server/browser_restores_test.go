package server

import (
	"context"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
	"ur-backupos/internal/state"
)

func TestBrowserRestorePreviewCreateScopeAndCSRF(t *testing.T) {
	f := configuredBrowserFixture(t, true)
	type session struct {
		client  *http.Client
		cookies []*http.Cookie
		csrf    string
	}
	login := func(name string) session {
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
		out := session{client: client, cookies: res.Cookies()}
		for _, cookie := range out.cookies {
			if cookie.Name == csrfCookieName {
				out.csrf = cookie.Value
			}
		}
		return out
	}
	operator, auditor := login("operator"), login("auditor")
	request := func(s session, method, path string, values url.Values) (int, string, string) {
		r, _ := http.NewRequest(method, f.URL+path, strings.NewReader(values.Encode()))
		if method == "POST" {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			r.Header.Set("Origin", f.URL)
		}
		for _, cookie := range s.cookies {
			r.AddCookie(cookie)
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
		return res.StatusCode, string(raw), res.Header.Get("Location")
	}
	if code, body, _ := request(auditor, "GET", "/admin/restores/new", nil); code != 200 || !strings.Contains(body, "Administrator or backup operator required") || strings.Contains(body, "/admin/restores/preview") {
		t.Fatal("auditor must see what is missing and no form", code)
	}
	if code, _, _ := request(auditor, "POST", "/admin/restores/preview", url.Values{"csrf": {auditor.csrf}}); code != 403 {
		t.Fatal("auditor restore", code)
	}
	for path, want := range map[string]int{"?point=hidden": 404, "?source=hidden": 404, "?source=alpha&point=hidden": 404, "?point=alpha&x=1": 400, "?point=../x": 400, "?point=alpha": 200, "?source=alpha": 200} {
		if code, _, _ := request(operator, "GET", "/admin/restores/new"+path, nil); code != want {
			t.Fatal("restore link", path, code)
		}
	}
	code, body, _ := request(operator, "GET", "/admin/restores/new", nil)
	if code != 200 || !strings.Contains(body, "alpha, Point ") || !strings.Contains(body, `<option value="restore-volume" selected>`) || strings.Contains(body, `value="hidden"`) {
		t.Fatal("scoped restore form", code)
	}
	match := regexp.MustCompile(`name="id" value="([^"]+)"`).FindStringSubmatch(body)
	if len(match) != 2 {
		t.Fatal("stable job ID missing")
	}
	id := html.UnescapeString(match[1])
	values := url.Values{"id": {id}, "point": {"alpha"}, "destination": {"restore-volume"}, "paths": {"docs/file\ndocs"}, "csrf": {operator.csrf}}
	count := func(want int) {
		inventory, err := f.server.state.Inventory(context.Background())
		if err != nil || len(inventory) != want {
			t.Fatal("unexpected work", len(inventory), want, err)
		}
	}
	count(2)
	copyValues := func() url.Values {
		out := url.Values{}
		for key, value := range values {
			out[key] = append([]string(nil), value...)
		}
		return out
	}
	bad := copyValues()
	bad.Set("csrf", "wrong")
	if code, _, _ := request(operator, "POST", "/admin/restores/preview", bad); code != 403 {
		t.Fatal("CSRF bypass", code)
	}
	bad = copyValues()
	bad["point"] = []string{"alpha", "hidden"}
	if code, _, _ := request(operator, "POST", "/admin/restores/preview", bad); code != 400 {
		t.Fatal("duplicate field", code)
	}
	bad = copyValues()
	bad.Set("paths", "../escape")
	if code, body, _ := request(operator, "POST", "/admin/restores/preview", bad); code != 422 || !strings.Contains(body, `aria-invalid="true"`) || !strings.Contains(body, "../escape") {
		t.Fatal("invalid selection lost", code)
	}
	if code, body, _ = request(operator, "POST", "/admin/restores/preview", values); code != 200 || !strings.Contains(body, "Restore preview") || !strings.Contains(body, "Change selection") || !strings.Contains(body, `name="paths" value="docs"`) {
		t.Fatal("canonical preview", code)
	}
	count(2)
	values.Set("paths", "docs")
	if code, body, _ := request(operator, "POST", "/admin/restores/new", values); code != 200 || !strings.Contains(body, "docs</textarea>") || !strings.Contains(body, id) || !strings.Contains(body, `data-unsaved="true"`) {
		t.Fatal("edit lost draft", code)
	}
	values.Set("paths", "docs\nAufträge\n<unsafe>.txt")
	for range 2 {
		code, _, location := request(operator, "POST", "/admin/restores/create", values)
		if code != 303 || location != "/admin/jobs/detail?id="+id {
			t.Fatal("create/retry", code, location)
		}
	}
	count(3)
	if code, body, _ := request(operator, "GET", "/admin/jobs/detail?id="+id, nil); code != 200 || (!strings.Contains(body, id) || !strings.Contains(body, "restore-volume") || !strings.Contains(body, "Selected paths") || !strings.Contains(body, "<code>docs</code>") || !strings.Contains(body, "<code>Aufträge</code>") || !strings.Contains(body, "<code>&lt;unsafe&gt;.txt</code>")) {
		t.Fatal("saved detail", code)
	}
	if code, body, _ := request(auditor, "GET", "/admin/jobs/detail?id="+id, nil); code != 200 || !strings.Contains(body, "<code>Aufträge</code>") {
		t.Fatal("scoped auditor lost literal selection", code)
	}
	if err := f.server.state.Enqueue(context.Background(), state.Job{ID: "legacy-restore", PolicyID: "alpha", Kind: "restore"}); err != nil {
		t.Fatal(err)
	}
	if code, body, _ := request(auditor, "GET", "/admin/jobs/detail?id=legacy-restore", nil); code != 200 || !strings.Contains(body, "The saved restore selection is unavailable.") || strings.Contains(body, "<code>docs</code>") {
		t.Fatal("historical job minted selection", code)
	}
	if err := f.server.state.RevokeIdentity(context.Background(), "operator", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := request(operator, "POST", "/admin/restores/create", values); code != 401 {
		t.Fatal("revoked session accepted", code)
	}
	count(4)
}
