package server

import (
	"strings"
	"testing"
)

// From a job every object it belongs to is one step away, and a restore point
// leads to its restore.
func TestJobLeadsToItsPlanTargetAndRestore(t *testing.T) {
	f := browserFixtureWithCapabilities(t, true, true)
	admin := catalogBrowserLogin(t, f, "admin")
	_, body := catalogBrowserCall(t, f, admin, "GET", "/admin/jobs/detail?id=alpha", nil)
	for _, href := range []string{"/admin/sources/detail?id=alpha", "/admin/plans/detail?id=alpha", "/admin/targets/detail?id=alpha", "/admin/restores/new?point=alpha"} {
		if !strings.Contains(body, `href="`+href+`"`) {
			t.Error("no way to", href)
		}
	}
	if _, body = catalogBrowserCall(t, f, admin, "GET", "/admin/jobs/detail?id=hidden", nil); strings.Contains(body, "/admin/restores/new?point=") {
		t.Error("restore offered for a job without a backup")
	}
}

// An empty list offers exactly one way to its first entry.
func TestEmptyListsOfferOneWay(t *testing.T) {
	f, admin, _ := computerConsole(t)
	b := f.server.browser
	for section, want := range map[string]string{"sources": connectPath, "plans": connectPath, "jobs": connectPath, "vault": ""} {
		if got := b.emptyAction(browserView{Section: section, CanManage: true, CanConnect: true}, false); got.Href != want {
			t.Error(section, got)
		}
	}
	if got := b.emptyAction(browserView{Section: "jobs", CanManage: true}, true); got.Href != "/admin/plans" {
		t.Error("jobs with a plan", got)
	}
	if got := b.emptyAction(browserView{Section: "plans"}, false); got.Href != "" {
		t.Error("offered without the right", got)
	}
	if _, body := catalogBrowserCall(t, f, admin, "GET", "/admin/jobs?state=failed", nil); strings.Contains(body, `<div class="empty"><h2>No matching entries</h2><div class="actions">`) {
		t.Error("a filter without a result is no empty list")
	}
}
