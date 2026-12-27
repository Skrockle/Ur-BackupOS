package server

import (
	"strings"
	"testing"
)

func TestSearchListsOnlyWhatTheViewerMayOpen(t *testing.T) {
	f := nightsFixture(t, nil)
	_, body := catalogBrowserCall(t, f, catalogBrowserLogin(t, f, "admin"), "GET", "/admin/vault", nil)
	for _, want := range []string{`data-href="/admin/sources/detail?id=erp-buchhaltung"`, `data-href="/admin/system/network"`, `data-href="/admin/identities"`} {
		if !strings.Contains(body, want) {
			t.Error("administrator misses", want)
		}
	}
	_, body = catalogBrowserCall(t, f, catalogBrowserLogin(t, f, "operator"), "GET", "/admin/vault", nil)
	if !strings.Contains(body, `data-href="/admin/sources/detail?id=alpha"`) || strings.Contains(body, "erp-buchhaltung") || strings.Contains(body, "/admin/system/network") || strings.Contains(body, "/admin/identities") {
		t.Error("operator search exceeds its scope")
	}
	if items := (browserView{Language: "de", CanManage: true}).Find(); items != nil {
		t.Error("search without a session", items)
	}
}
