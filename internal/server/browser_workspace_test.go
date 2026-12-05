package server

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"ur-backupos/internal/state"
)

func TestBrowserConfigurationFlowScopeCSRFAndPersistence(t *testing.T) {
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
	for _, path := range []string{"/admin/sources/new", "/admin/targets/new", "/admin/plans/new", "/admin/energy"} {
		if code, _ := request(operator, "GET", path, nil); code != 403 {
			t.Fatal("operator configuration access", path, code)
		}
	}
	for _, path := range []string{"/admin/sources/detail?id=hidden", "/admin/targets/detail?id=hidden", "/admin/plans/detail?id=hidden", "/admin/jobs/detail?id=hidden"} {
		if code, body := request(operator, "GET", path, nil); code != 404 || strings.Contains(body, ">hidden<") {
			t.Fatal("direct object leak", path, code)
		}
	}
	if code, _ := request(admin, "POST", "/admin/sources/new", url.Values{"csrf": {"bad"}, "id": {"new-nas"}, "kind": {"qnap"}}); code != 403 {
		t.Fatal("CSRF bypass", code)
	}
	post := func(path string, values url.Values, intended int) {
		values.Set("csrf", admin.csrf)
		if code, _ := request(admin, "POST", path, values); code != intended {
			t.Fatal(path, code, intended)
		}
	}
	post("/admin/sources/new", url.Values{"id": {"new-nas"}, "kind": {"qnap"}, "unexpected": {"x"}}, 400)
	post("/admin/sources/new", url.Values{"id": {"new-nas"}, "kind": {"qnap"}}, 303)
	post("/admin/targets/new", url.Values{"id": {"new-target"}, "kind": {"local"}}, 303)
	invalid := url.Values{"id": {"nightly"}, "source": {"new-nas"}, "target": {"new-target"}, "schedule": {"daily"}, "time": {"25:00"}, "zone": {"Europe/Berlin"}, "csrf": {admin.csrf}}
	code, body := request(admin, "POST", "/admin/plans/new", invalid)
	if code != 422 || !strings.Contains(body, `value="nightly"`) || !strings.Contains(body, `id="field-time"`) || !strings.Contains(body, `aria-invalid="true"`) {
		t.Fatal("lost form/validation", code)
	}
	invalid.Set("time", "02:30")
	post("/admin/plans/new", invalid, 303)
	if code, body = request(admin, "GET", "/admin/plans/detail?id=nightly", nil); code != 200 || !strings.Contains(body, "02:30 · Europe/Berlin") || !strings.Contains(body, "new-target") {
		t.Fatal("persistent plan detail", code)
	}
	post("/admin/plans/new", invalid, 422)
	if code, body = request(admin, "GET", "/admin/sources/detail?id=new-nas", nil); code != 200 || !strings.Contains(body, "Last confirmed backup") || !strings.Contains(body, "Unknown") || !strings.Contains(body, "No jobs") {
		t.Fatal("source detail must show unknown last backup and no jobs", code)
	}
	// Valid legacy configurations may have multiple schedules for one policy.
	// Details must show every time rather than silently replacing the first one.
	if err := f.server.state.CreateSchedule(context.Background(), state.Schedule{ID: "nightly-extra", PolicyID: "nightly", Zone: "UTC", Hour: 14}); err != nil {
		t.Fatal(err)
	}
	if code, body = request(admin, "GET", "/admin/plans/detail?id=nightly", nil); code != 200 || !strings.Contains(body, "02:30 · Europe/Berlin") || !strings.Contains(body, "14:00 · UTC") {
		t.Fatal("detail hid a configured schedule", code)
	}
	if code, body = request(admin, "GET", "/admin/plans", nil); code != 200 || !strings.Contains(body, "2 scheduled times") {
		t.Fatal("schedule summary hid multiple times", code)
	}

	for _, path := range []string{"/admin/pools", "/admin/pools/new", "/admin/pools/detail?id=batch"} {
		if code, _ := request(operator, "GET", path, nil); code != 403 {
			t.Fatal("operator pool disclosure", code)
		}
	}
	pool := url.Values{"id": {"batch"}, "time": {"02:00"}, "zone": {"Europe/Berlin"}, "window": {"240"}, "parallel": {"2"}, "cpu": {"75"}, "memory": {"85"}, "io": {"10"}, "network": {"800"}, "gap": {"20"}, "policy": {"alpha", "nightly"}}
	pool.Set("csrf", "bad")
	if code, _ := request(admin, "POST", "/admin/pools/new", pool); code != 403 {
		t.Fatal("pool CSRF bypass", code)
	}
	pool.Set("csrf", admin.csrf)
	pool["id"] = []string{"batch", "other"}
	if code, _ := request(admin, "POST", "/admin/pools/new", pool); code != 400 {
		t.Fatal("duplicate scalar", code)
	}
	pool.Set("id", "batch")
	pool["policy"] = []string{"nightly", "nightly"}
	if code, body := request(admin, "POST", "/admin/pools/new", pool); code != 422 || !strings.Contains(body, `value="nightly" checked`) {
		t.Fatal("invalid membership lost selection", code)
	}
	pool["policy"] = []string{"alpha", "nightly"}
	post("/admin/pools/new", pool, 303)
	if code, body := request(admin, "GET", "/admin/pools/detail?id=batch", nil); code != 200 || !strings.Contains(body, "CPU 75%") || !strings.Contains(body, "nightly") || strings.Contains(body, "Denied identity/browser") {
		t.Fatal("pool detail", code)
	}
	if code, body := request(admin, "GET", "/admin/plans/detail?id=nightly", nil); code != 200 || !strings.Contains(body, "Job pool · 02:00") || strings.Contains(body, "02:30 · Europe/Berlin") {
		t.Fatal("individual schedule still presented active", code)
	}
	post("/admin/pools/new", pool, 422)

	// Metadata creation must never manufacture job execution or backup readiness.
	snapshot, err := f.server.state.Snapshot(context.Background())
	if err != nil || len(snapshot.Jobs) != 2 || len(snapshot.Sources) != 3 || len(snapshot.Policies) != 3 {
		t.Fatal("configuration manufactured execution", err)
	}
	schedules, err := f.server.state.Schedules(context.Background())
	if err != nil || len(schedules) != 2 {
		t.Fatal("schedule not stored", err)
	}
	events, err := f.server.state.VaultAudit(context.Background(), state.LocalVaultCaller())
	if err != nil {
		t.Fatal(err)
	}
	accepted := 0
	for _, e := range events {
		if e.Accepted && strings.HasPrefix(e.Action, "configuration.") {
			accepted++
		}
	}
	if accepted != 4 {
		t.Fatal("missing atomic audit", accepted)
	}
	if code, body = request(admin, "GET", "/admin/jobs?state=failed", nil); code != 200 || strings.Contains(body, `href="/admin/jobs/detail?id=alpha"`) {
		t.Fatal("status filter ignored", code)
	}
	if code, _ = request(admin, "GET", "/admin/jobs?state=arbitrary", nil); code != 400 {
		t.Fatal("invalid status filter")
	}
}
