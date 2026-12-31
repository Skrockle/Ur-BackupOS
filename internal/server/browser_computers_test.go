package server

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ur-backupos/internal/secrets"
	"ur-backupos/internal/state"
	"ur-backupos/internal/testsupport"
)

func computerConsole(t *testing.T) (*browserFixture, catalogBrowserSession, string) {
	t.Helper()
	root := testsupport.TempDir(t)
	at := func(name string) string { return filepath.Join(root, name) }
	plans := AgentPlans{Directory: at("plans"), RuntimeDirectory: at("runtime"), ProgramDirectory: at("programs"), VaultIdentity: at("vault/identity.txt"), Setup: &PoolSetup{SpoolDirectory: at("spool"), Endpoint: "https://127.0.0.1:9120", CACertPath: at("ca.pem"), RecoveryRecipient: at("recipient.txt")}}
	if err := InitializeAgentPlans(plans); err != nil {
		t.Fatal(err)
	}
	f, admin, _ := separateConsole(t, func(c *Config) { c.AgentPlans = &plans })
	return f, admin, root
}

func TestComputerPageStartsAndContinuesASetup(t *testing.T) {
	f, admin, root := computerConsole(t)
	call := func(method, path string, v url.Values) (int, string) {
		if v != nil {
			v.Set("csrf", admin.csrf)
		}
		return catalogBrowserCall(t, f, admin, method, path, v)
	}
	if err := secrets.InitializeIdentity(filepath.Join(root, "computer")); err != nil {
		t.Fatal(err)
	}
	recipient, err := secrets.ReadRecipient(filepath.Join(root, "computer/recipient.txt"))
	if err != nil {
		t.Fatal(err)
	}
	form := func() url.Values {
		return url.Values{"name": {"laptop"}, "request": {computerRequest(t, filepath.Join(root, "request"), filepath.Join(root, "computer/recipient.txt"), recipient)}, "path": {"/home/data"}, "retention": {"14"}, "quota": {"500"}, "unit": {"GB"}, "time": {"02:30"}, "zone": {"Europe/Berlin"}}
	}()
	// Without a pool there is a way to it and no form.
	if code, body := call("GET", "/admin/agents/setup", nil); code != 200 || !strings.Contains(body, `href="/admin/storage/pool"`) || strings.Contains(body, `name="request"`) {
		t.Fatal("page without pool", code)
	}
	if code, _ := call("POST", "/admin/agents/setup", form); code != 409 {
		t.Fatal("setup without pool", code)
	}
	if _, body := call("GET", "/admin/plans", nil); !strings.Contains(body, "No storage pool") {
		t.Fatal("plan list hides the missing pool")
	}
	if err := os.WriteFile(filepath.Join(root, "ca.pem"), []byte("synthetic"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, body := call("GET", "/admin/agents/setup", nil)
	for field := range form {
		if code != 200 || (field != "csrf" && !strings.Contains(body, `name="`+field+`"`)) {
			t.Fatal("form field missing", field, code)
		}
	}
	for field, value := range map[string]string{"name": "Büro", "request": "nope", "path": "home", "retention": "0", "quota": "", "time": "2:30", "zone": "Mars/Base"} {
		bad := url.Values{}
		for k, v := range form {
			bad[k] = v
		}
		bad.Set(field, value)
		code, body := call("POST", "/admin/agents/setup", bad)
		if code != 422 || strings.Count(body, `aria-invalid="true"`) != 1 || !strings.Contains(body, `id="error-`+field+`"`) || (field != "path" && !strings.Contains(body, `value="/home/data"`)) {
			t.Fatal("wrong field not marked", field, code)
		}
	}
	extra := url.Values{"agent": {"other"}}
	for k, v := range form {
		extra[k] = v
	}
	if code, _ := call("POST", "/admin/agents/setup", extra); code != 400 {
		t.Fatal("unknown field accepted", code)
	}
	// The pool helper does not exist here: the setup stops and can continue.
	if code, _ := call("POST", "/admin/agents/setup", form); code != 303 {
		t.Fatal("setup not started", code)
	}
	f.server.browser.computers.work.Wait()
	if code, body := call("GET", "/admin/agents/setup", nil); code != 200 || !strings.Contains(body, `data-computer="laptop"`) || !strings.Contains(body, "Setup interrupted") || !strings.Contains(body, `action="/admin/agents/setup/resume"`) {
		t.Fatal("interrupted setup not shown", code)
	}
	if _, body := call("GET", "/admin/plans", nil); !strings.Contains(body, "Computer not set up") || strings.Contains(body, "Next run") {
		t.Fatal("plan list promises a run")
	}
	if _, body := call("GET", "/admin/plans/detail?id=laptop", nil); !strings.Contains(body, `href="/admin/agents/setup"`) {
		t.Fatal("no way from the plan to its setup")
	}
	if code, _ := call("POST", "/admin/agents/setup/resume", url.Values{"id": {"laptop"}}); code != 303 {
		t.Fatal("not continued", code)
	}
	if code, _ := call("POST", "/admin/agents/setup/resume", url.Values{"id": {"unknown"}}); code != 404 {
		t.Fatal("unknown setup", code)
	}
	for _, action := range []string{"again", "resume", "rescue", "file"} {
		if code, _ := call("GET", "/admin/agents/setup/"+action, nil); code != 405 {
			t.Fatal("action by GET", action, code)
		}
	}
	for _, action := range []string{"rescue", "file"} {
		if code, _ := call("POST", "/admin/agents/setup/"+action, url.Values{"id": {"laptop"}}); code != 503 {
			t.Fatal("file of an unfinished setup", action, code)
		}
		if code, _ := call("POST", "/admin/agents/setup/"+action, url.Values{"id": {"../laptop"}}); code != 404 {
			t.Fatal("unknown setup", action, code)
		}
	}
	f.server.browser.computers.work.Wait()
	if code, _ := call("POST", "/admin/agents/setup", form); code != 409 {
		t.Fatal("name used twice", code)
	}
}

func TestComputerPageNeedsPlansAndAdministrator(t *testing.T) {
	f := liveBrowserFixture(t)
	if code, _ := catalogBrowserCall(t, f, catalogBrowserLogin(t, f, "operator"), "GET", connectPath, nil); code != 403 {
		t.Fatal("operator", code)
	}
	admin := catalogBrowserLogin(t, f, "admin")
	for _, path := range []string{connectPath, connectPath + "/again", connectPath + "/file"} {
		if code, _ := catalogBrowserCall(t, f, admin, "POST", path, url.Values{"csrf": {admin.csrf}}); code != 403 {
			t.Fatal("setup without a pool of this appliance", path, code)
		}
	}
	if code, _ := catalogBrowserCall(t, f, admin, "GET", agentPackagePath, nil); code != 404 {
		t.Fatal("programs without a package", code)
	}
	if code, _ := catalogBrowserCall(t, f, admin, "GET", invitePath, nil); code != 303 {
		t.Fatal("second page to connect a computer", code)
	}
	if _, body := catalogBrowserCall(t, f, admin, "GET", connectPath, nil); strings.Contains(body, `name="path"`) || strings.Contains(body, "<td>active</td>") || !strings.Contains(body, "Active") {
		t.Fatal("agent list")
	}
	if _, body := catalogBrowserCall(t, f, admin, "GET", "/admin/identities", nil); strings.Contains(body, "<td>active</td>") {
		t.Fatal("raw identity state")
	}
}

// The computer names a reached limit until a later backup of its plan ends
// otherwise.
func TestComputerRowNamesTheReachedLimit(t *testing.T) {
	failed := state.Job{ID: "b", PolicyID: "laptop", Kind: "backup", State: "failed", FailureClass: "quota", FinishedAt: 20}
	earlier := state.Job{ID: "a", PolicyID: "laptop", Kind: "backup", State: "succeeded", FinishedAt: 10}
	for name, c := range map[string]struct {
		jobs []state.Job
		want bool
	}{
		"no backup":        {nil, false},
		"limit":            {[]state.Job{failed, earlier}, true},
		"next is waiting":  {[]state.Job{failed, {ID: "c", PolicyID: "laptop", Kind: "backup", State: "queued"}}, true},
		"later success":    {[]state.Job{failed, {ID: "c", PolicyID: "laptop", Kind: "backup", State: "succeeded", FinishedAt: 30}}, false},
		"later failure":    {[]state.Job{failed, {ID: "c", PolicyID: "laptop", Kind: "backup", State: "failed", FailureClass: "canceled", FinishedAt: 30}}, false},
		"restore between":  {[]state.Job{failed, {ID: "c", PolicyID: "laptop", Kind: "restore", State: "succeeded", FinishedAt: 30}}, true},
		"another computer": {[]state.Job{{ID: "c", PolicyID: "desk", Kind: "backup", State: "failed", FailureClass: "quota", FinishedAt: 30}}, false},
	} {
		row := computerRow(browserView{Language: "en"}, ComputerStatus{Setup: ComputerSetup{Name: "laptop"}, Step: ComputerPrepared, Rescued: true}, planRunFacts{Jobs: c.jobs})
		if (row.Limit == "pool-laptop") != c.want || (row.Text == "Storage limit reached") != c.want || c.want && row.State != "failed" {
			t.Errorf("%s: %+v", name, row)
		}
	}
}

func TestSuggestedLimitIsHalfOfTheFreeSpaceRoundedDown(t *testing.T) {
	for free, want := range map[float64][2]string{
		0: {"", "GB"}, 1.9e9: {"", "GB"}, 2e9: {"1", "GB"}, 39e9: {"10", "GB"}, 1.3e12: {"600", "GB"},
		2e12: {"1", "TB"}, 10.9e12: {"5", "TB"}, 47e12: {"20", "TB"},
	} {
		amount, unit := suggestQuota(free)
		if amount != want[0] || unit != want[1] {
			t.Fatal(free, amount, unit)
		}
		if bytes, ok := parseQuota(amount, unit); !ok || float64(bytes) > free/2 {
			t.Fatal("not a valid limit", free, bytes)
		}
	}
}

func TestLimitAboveTheFreeSpaceNeedsASecondSubmission(t *testing.T) {
	f, admin, _, _ := connectFixture(t)
	code, body := catalogBrowserCall(t, f, admin, "GET", connectPath, nil)
	if code != 200 || !strings.Contains(body, `name="quota" value="5"`) || !strings.Contains(body, `value="TB" selected`) || !strings.Contains(body, "Free in the storage pool: 10.9 TB") {
		t.Fatal("no suggestion next to the free space", code)
	}
	form := url.Values{"csrf": {admin.csrf}, "name": {"laptop"}, "path": {"/home/data"}, "retention": {"14"}, "quota": {"12"}, "unit": {"TB"}, "time": {"02:30"}, "zone": {"Europe/Berlin"}}
	for _, over := range []string{"", "11000000000000"} { // an earlier confirmation of another amount
		if over != "" {
			form.Set("over", over)
		}
		code, body = catalogBrowserCall(t, f, admin, "POST", connectPath, form)
		if code != 422 || !strings.Contains(body, "above the free space") || !strings.Contains(body, `name="over" value="12000000000000"`) || !strings.Contains(body, `name="quota" value="12"`) || !strings.Contains(body, "10.9 TB") {
			t.Fatal("limit above the free space without notice", over, code)
		}
	}
	form.Set("over", "12000000000000")
	if code, _ = catalogBrowserCall(t, f, admin, "POST", connectPath, form); code != 303 {
		t.Fatal("confirmed limit refused", code)
	}
	form.Del("over")
	form.Set("name", "desk")
	form.Set("quota", "10.9")
	if code, _ = catalogBrowserCall(t, f, admin, "POST", connectPath, form); code != 303 {
		t.Fatal("limit within the free space refused", code)
	}
}
