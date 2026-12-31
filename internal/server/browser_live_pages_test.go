package server

import (
	"regexp"
	"strings"
	"testing"
)

func TestPagesWithStateMarkWhatTheyAskFor(t *testing.T) {
	f := liveBrowserFixture(t)
	admin := catalogBrowserLogin(t, f, "admin")
	for path, part := range map[string]string{
		"/admin/overview": "content", "/admin/activity": "activities", "/admin/sources": "content", "/admin/sources/detail?id=alpha": "content",
		"/admin/plans": "content", "/admin/jobs": "content", "/admin/jobs/detail?id=alpha": "content", "/admin/targets": "content", "/admin/storage": "content",
	} {
		code, body := catalogBrowserCall(t, f, admin, "GET", path, nil)
		if code != 200 || !strings.Contains(body, `data-live="`+part+`"`) {
			t.Error(path, code, "does not mark its state")
		}
		ids := map[string]bool{}
		for _, m := range regexp.MustCompile(`data-live="([a-z-]*)"`).FindAllStringSubmatch(body, -1) {
			if ids[m[1]] {
				t.Error(path, "marks twice", m[1])
			}
			ids[m[1]] = true
		}
	}
	// What somebody fills in is never asked for.
	for _, path := range []string{"/admin/sources/new", "/admin/targets/new"} {
		if _, body := catalogBrowserCall(t, f, admin, "GET", path, nil); strings.Contains(body, `data-live="content"`) {
			t.Error(path, "replaces its form")
		}
	}
}
