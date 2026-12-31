package server

import (
	"context"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/state"
	"ur-backupos/internal/storageprov"
)

func TestActivitiesShowEachRoleOnlyItsOwnWork(t *testing.T) {
	f, admin, h := poolRunFixture(t)
	f.server.browser.diskObserver = fakeLsblk{lsblkJSON(t)}
	ctx, st := context.Background(), f.server.state
	claim, err := st.ClaimNext(ctx, time.Now().UTC(), 8, 10*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.answer(t, "running", storageprov.StepDisks, 3); err != nil {
		t.Fatal(err)
	}
	sections := func(body string) (string, string, string) {
		t.Helper()
		_, rest, ok := strings.Cut(body, `id="activity-running"`)
		run, done, ok2 := strings.Cut(rest, `id="activity-done"`)
		if !ok || !ok2 {
			t.Fatal("page has no lists")
		}
		run, wait, _ := strings.Cut(run, `id="activity-waiting"`)
		return run, wait, done
	}
	code, body := catalogBrowserCall(t, f, admin, "GET", activityPath, nil)
	run, wait, done := sections(body)
	if code != 200 || !strings.Contains(run, "/admin/jobs/detail?id="+claim.ID) || !strings.Contains(run, "Encrypt and format the disks") || !strings.Contains(wait, "/admin/jobs/detail?id=") || !strings.Contains(body, "Activity: 2 running") || !strings.Contains(body, "data-live-busy ") {
		t.Fatal(code, body)
	}
	if strings.Contains(done, "Create pool") {
		t.Fatal("running pool among the finished")
	}
	operator := catalogBrowserLogin(t, f, "operator")
	_, body = catalogBrowserCall(t, f, operator, "GET", activityPath, nil)
	if !strings.Contains(body, "Activity: 1 running") || !strings.Contains(body, `data-live-busy="10"`) {
		t.Fatal("operator does not see the job", body)
	}
	if strings.Contains(body, "detail?id=hidden") || strings.Contains(body, ">hidden<") || strings.Contains(body, "/admin/storage/pool") {
		t.Fatal("operator sees foreign work", body)
	}
	// The head of every other page carries the same number.
	if _, body = catalogBrowserCall(t, f, operator, "GET", "/admin/overview", nil); !strings.Contains(body, "Activity: 1 running") {
		t.Fatal("no number in the head")
	}
	if err := h.answer(t, "done", "done", 0); err != nil {
		t.Fatal(err)
	}
	if err := st.Resolve(ctx, claim, time.Now().UTC(), state.Outcome{JobID: claim.ID, ExecutionID: claim.ExecutionID, Status: state.Committed, Reference: strings.Repeat("a", 64), Quiescent: true}); err != nil {
		t.Fatal(err)
	}
	_, body = catalogBrowserCall(t, f, admin, "GET", activityPath, nil)
	if _, _, done = sections(body); !strings.Contains(done, "Create pool") || !strings.Contains(done, "/admin/jobs/detail?id="+claim.ID) || !strings.Contains(body, "Activity: 0 running") {
		t.Fatal("finished work missing", body)
	}
}
