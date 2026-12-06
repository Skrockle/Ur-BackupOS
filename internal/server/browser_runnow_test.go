package server

import (
	"net/url"
	"strings"
	"testing"
)

func TestRunNowQueuesOnePlanJobForAdministrators(t *testing.T) {
	f := liveBrowserFixture(t)
	admin := catalogBrowserLogin(t, f, "admin")
	if code, body := catalogBrowserCall(t, f, admin, "GET", "/admin/plans/detail?id=alpha", nil); code != 200 || !strings.Contains(body, "Back up now") {
		t.Fatal("button missing", code)
	}
	post := func(c catalogBrowserSession, id string) int {
		code, _ := catalogBrowserCall(t, f, c, "POST", "/admin/plans/run", url.Values{"csrf": {c.csrf}, "id": {id}})
		return code
	}
	if code := post(admin, "nope"); code != 404 {
		t.Fatal("unknown plan", code)
	}
	before, _ := catalogBrowserCall(t, f, admin, "GET", "/admin/jobs", nil)
	if code := post(admin, "alpha"); code != 303 {
		t.Fatal("queue", code)
	}
	after, body := catalogBrowserCall(t, f, admin, "GET", "/admin/jobs", nil)
	if after != 200 || before != 200 || !strings.Contains(body, "backup-") {
		t.Fatal("job not listed")
	}
	op := catalogBrowserLogin(t, f, "operator")
	if code := post(op, "alpha"); code != 403 {
		t.Fatal("operator", code)
	}
}
