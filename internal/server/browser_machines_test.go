package server

import (
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/state"
)

func TestMachineListAndDetail(t *testing.T) {
	f := nightsFixture(t, nil)
	admin := catalogBrowserLogin(t, f, "admin")
	get := func(c string) (int, string) { return catalogBrowserCall(t, f, admin, "GET", c, nil) }
	rows := func(path string) []string {
		t.Helper()
		code, body := get(path)
		if code != 200 {
			t.Fatal(path, code)
		}
		var ids []string
		for _, part := range strings.Split(body, `data-machine="`)[1:] {
			ids = append(ids, part[:strings.IndexByte(part, '"')])
		}
		return ids
	}
	same := func(path, want string) {
		t.Helper()
		if got := strings.Join(rows(path), " "); got != want {
			t.Errorf("%s: %s, want %s", path, got, want)
		}
	}
	same("/admin/sources", "alpha db-01 erp-buchhaltung file-01 git-01 hidden mail-01 nas-lager web-01")
	same("/admin/sources?sort=-id&q=e", "erp-buchhaltung")
	same("/admin/sources?filter=attention", "erp-buchhaltung nas-lager web-01")
	same("/admin/sources?sort=-bytes", "erp-buchhaltung file-01 alpha db-01 git-01 hidden mail-01 nas-lager web-01")
	same("/admin/sources?filter=attention&sort=-last", "erp-buchhaltung nas-lager web-01")
	if ids := rows("/admin/sources?sort=state"); ids[0] != "erp-buchhaltung" {
		t.Error("worst state first", ids)
	}
	for _, bad := range []string{"?sort=x", "?sort=-", "?filter=x", "?page=0", "?q=A%20b", "?state=failed", "?sort=id&sort=last", "/detail", "/detail?id=db-01&job=BAD", "/detail?id=db-01&view=x"} {
		if code, _ := get("/admin/sources" + bad); code != 400 {
			t.Error("accepted", bad, code)
		}
	}
	if _, body := get("/admin/sources"); !strings.Contains(body, "Never restored") || strings.Contains(body, "In the pool") {
		t.Error("filters shown, and no size without a measurement")
	}

	code, body := get("/admin/sources/detail?id=erp-buchhaltung&job=erp-buchhaltung-05")
	if code != 200 || !strings.Contains(body, `aria-current="true"><i data-state="succeeded"`) || !strings.Contains(body, "Restore points (25)") || !strings.Contains(body, "History (28)") || !strings.Contains(body, `action="/admin/plans/run"`) || !strings.Contains(body, "<dd>1.2 TB</dd>") || strings.Count(body, `<td class="num">3.1 GB</td>`) != 25 {
		t.Error("detail", code)
	}
	if _, body = get("/admin/sources/detail?id=erp-buchhaltung"); !strings.Contains(body, "Backup, ") || !strings.Contains(body, `href="/admin/jobs/detail?id=erp-buchhaltung-00"`) {
		t.Error("the latest backup is not selected")
	}
	if _, body = get("/admin/sources/detail?id=erp-buchhaltung&view=jobs&page=2"); strings.Count(body, "<tbody><tr>") != 1 || strings.Count(body, "<tr><td>") != 3 {
		t.Error("second page of the history")
	}
	if code, _ = get("/admin/sources/detail?id=erp-buchhaltung&job=db-01-05"); code != 404 {
		t.Error("job of another computer", code)
	}
	if _, body = get("/admin/sources/detail?id=mail-01"); strings.Contains(body, "/admin/plans/run") || !strings.Contains(body, "Computer not set up") {
		t.Error("backup offered for a plan that cannot run")
	}
	if code, body = get("/admin/sources/detail?id=web-01"); code != 200 || !strings.Contains(body, "No backup yet") {
		t.Error("computer without a backup", code)
	}

	operator := catalogBrowserLogin(t, f, "operator")
	if _, body = catalogBrowserCall(t, f, operator, "GET", "/admin/sources", nil); strings.Contains(body, "erp-buchhaltung") || strings.Contains(body, "/admin/sources/new") || !strings.Contains(body, `data-machine="alpha"`) {
		t.Error("list of the operator")
	}
	for _, path := range []string{"/admin/sources/detail?id=db-01", "/admin/sources/detail?id=alpha&job=db-01-05"} {
		if code, _ = catalogBrowserCall(t, f, operator, "GET", path, nil); code != 404 {
			t.Error("foreign computer", path, code)
		}
	}
	if _, body = catalogBrowserCall(t, f, operator, "GET", "/admin/sources/detail?id=alpha", nil); strings.Contains(body, "/admin/plans/run") {
		t.Error("operator is offered a backup")
	}
}

// A bucket that several computers fill says nothing about one of them.
func TestMachineSizeOnlyForOwnBuckets(t *testing.T) {
	n := func(v uint64) *uint64 { return &v }
	b := &browserUI{targetBuckets: map[string][]string{"t1": {"b1"}, "t2": {"b2"}, "t3": {"b1"}, "t4": {"b4"}}}
	observed := map[string]storageBucket{"b1": {Name: "b1", SizeBytes: n(10)}, "b2": {Name: "b2", SizeBytes: n(5)}, "b4": {Name: "b4"}}
	own := []state.Policy{{ID: "p1", SourceID: "a", TargetID: "t1"}, {ID: "p2", SourceID: "a", TargetID: "t2"}}
	size := func(all ...state.Policy) (uint64, bool) {
		d := machineData{policies: all, inventory: state.Snapshot{Policies: own, Targets: []state.Target{{ID: "t1"}, {ID: "t2"}, {ID: "t4"}}}}
		return d.size(b, "a", observed)
	}
	if v, ok := size(own...); !ok || v != 15 {
		t.Fatal(v, ok)
	}
	for name, other := range map[string]state.Policy{
		"shared target": {ID: "x", SourceID: "z", TargetID: "t2"},
		"shared bucket": {ID: "x", SourceID: "z", TargetID: "t3"},
		"hidden target": {ID: "x", SourceID: "a", TargetID: "t9"},
	} {
		if _, ok := size(append([]state.Policy{other}, own...)...); ok {
			t.Error(name, "counted")
		}
	}
	own = []state.Policy{{ID: "p1", SourceID: "a", TargetID: "t4"}}
	if _, ok := size(own...); ok {
		t.Error("unmeasured bucket counted")
	}
	if at, text := (machineData{}).next(browserView{Language: "de"}, "a"); !at.Equal(time.Time{}) || text != "Ohne Plan" {
		t.Error(at, text)
	}
}
