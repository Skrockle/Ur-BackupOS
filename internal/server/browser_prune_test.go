package server

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// The maintenance workspace: the admission form is Administrator-only, the
// CSRF contract applies, a valid admission queues a durable prune job and the
// invalid parameters are rejected without a record.
func TestBrowserPruneFlowAdmissionCSRFAndRoles(t *testing.T) {
	f := liveBrowserFixture(t)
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
		for _, c := range out.cookies {
			if c.Name == csrfCookieName {
				out.csrf = c.Value
			}
		}
		return out
	}
	admin, operator := login("admin"), login("operator")
	request := func(s session, method, path string, form url.Values) (int, string) {
		r, _ := http.NewRequest(method, f.URL+path, strings.NewReader(form.Encode()))
		if method == "POST" {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			r.Header.Set("Origin", f.URL)
		}
		for _, c := range s.cookies {
			r.AddCookie(c)
		}
		r.AddCookie(&http.Cookie{Name: languageCookie, Value: "en"})
		res, err := s.client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(res.Body)
		res.Body.Close()
		return res.StatusCode, string(data)
	}
	// The operator has no maintenance access.
	if code, _ := request(operator, "GET", "/admin/prune/new", nil); code != 403 {
		t.Fatal("operator maintenance access", code)
	}
	if code, _ := request(operator, "GET", "/admin/prune", nil); code != 403 {
		t.Fatal("operator maintenance list", code)
	}
	// The form renders for the administrator.
	if code, body := request(admin, "GET", "/admin/prune/new", nil); code != 200 || !strings.Contains(body, "Protection window") {
		t.Fatal("maintenance form", code)
	}
	// The CSRF contract: without the token the admission is rejected.
	form := url.Values{"policy": {"alpha"}, "window": {"168h"}, "keep": {"3"}}
	if code, _ := request(admin, "POST", "/admin/prune/new", form); code != 403 {
		t.Fatal("admission without CSRF", code)
	}
	form.Set("csrf", admin.csrf)
	// The invalid window: no record.
	if code, body := request(admin, "POST", "/admin/prune/new", url.Values{"csrf": {admin.csrf}, "policy": {"alpha"}, "window": {"5m"}, "keep": {"3"}}); code != 400 || !strings.Contains(body, "Check the input") {
		t.Fatal("invalid window admitted", code)
	}
	// The unknown policy: no record.
	if code, _ := request(admin, "POST", "/admin/prune/new", url.Values{"csrf": {admin.csrf}, "policy": {"noplus"}, "window": {"168h"}, "keep": {"3"}}); code != 400 {
		t.Fatal("unknown policy admitted", code)
	}
	// The valid admission: a durable queued prune job.
	if code, _ := request(admin, "POST", "/admin/prune/new", form); code != 303 {
		t.Fatal("valid admission", code)
	}
	code, body := request(admin, "GET", "/admin/prune", nil)
	if code != 200 || !strings.Contains(body, "168h0m0s") || !strings.Contains(body, ">3<") || !strings.Contains(body, ">Maintenance<") {
		t.Fatal("maintenance list without the queued job", code)
	}
}
