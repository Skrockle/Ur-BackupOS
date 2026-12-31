package server

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/hostpower"
)

func TestHandoffStageComparesRequestAndAnswer(t *testing.T) {
	dir, now := t.TempDir(), time.Now()
	touch := func(name string, at time.Time) {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	expect := func(want string) {
		t.Helper()
		if got := handoffStage(dir, handoffWait, now); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
	expect("")
	touch("status.json", now.Add(-time.Hour)) // the start of the system
	expect("")
	touch("request.json", now.Add(-5*time.Second))
	expect(handoffWorking)
	touch("request.json", now.Add(-handoffWait))
	expect(handoffSilent)
	touch("status.json", now)
	expect("")
	if err := os.Remove(filepath.Join(dir, "status.json")); err != nil {
		t.Fatal(err)
	}
	expect(handoffSilent)
}

// The answer to a form that may stop the server goes on asking for the page.
func TestAnswerToAFormFollowsItsPage(t *testing.T) {
	f, _ := powerFixture(t)
	f.server.browser.services = syntheticServices
	admin := catalogBrowserLogin(t, f, "admin")
	post := func(path, id string) (int, string) {
		return catalogBrowserCall(t, f, admin, "POST", path, url.Values{"csrf": {admin.csrf}, "id": {id}})
	}
	for _, c := range []struct{ page, action string }{{servicesPath, hostpower.RestartStorage}, {"/admin/system/power", hostpower.Restart}} {
		follows := `data-live-view="` + c.page + `"`
		if code, body := post(c.page+"/start", c.action); code != 200 || !strings.Contains(body, follows) || !strings.Contains(body, "data-live-restart") {
			t.Fatal(c.page, "does not follow", code)
		}
		if code, body := post(c.page+"/start", c.action); code != 409 || strings.Contains(body, "data-live-view") {
			t.Fatal(c.page, "refused answer follows", code)
		}
		if code, body := post(c.page+"/cancel", ""); code == 200 && !strings.Contains(body, follows) {
			t.Fatal(c.page, "cancelled page does not follow")
		} else if code != 200 {
			t.Fatal(c.page, code)
		}
	}
}
