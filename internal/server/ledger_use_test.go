package server

import (
	"context"
	"errors"
	"testing"
	"time"

	"ur-backupos/internal/state"
)

func TestFullRecordsAreNamedAndReportedOnce(t *testing.T) {
	n, _, tick := watched(t)
	now := time.Date(2026, 12, 27, 8, 0, 0, 0, time.UTC)
	n.now = func() time.Time { now = now.Add(time.Minute); return now }
	use := []state.LedgerUse{{Name: state.LedgerVaultEvents, Limit: 100}, {Name: state.LedgerJobs, Used: 10, Limit: 100}}
	var fault error
	n.ui.ledgerUse = func(context.Context, time.Time) ([]state.LedgerUse, error) { return use, fault }
	v := browserView{Language: "en", Zone: time.UTC, CanManage: true}
	full := time.Date(2031, 3, 4, 5, 0, 0, 0, time.UTC).Unix()
	for _, step := range []struct {
		used         int64
		message, now string
	}{
		{79, "", ""},
		{80, "Security ledger: 80 % used", "attention Security ledger: 80 % used /admin/audit"},
		{84, "", "attention Security ledger: 84 % used /admin/audit"},
		{95, "Security ledger: 95 % used", "failed Security ledger: 95 % used /admin/audit"},
		{99, "", "failed Security ledger: 99 % used /admin/audit"},
	} {
		use[0].Used, use[0].FullAt = step.used, full
		got := tick(0)
		if step.message == "" {
			none(t, got)
		} else {
			one(t, got, step.message, "Expected to be full on", "2031", `"records"`)
		}
		open := ""
		for _, p := range n.ui.ledgerPoints(context.Background(), v, now) {
			open += p.State + " " + p.Text + " " + p.Href
		}
		if open != step.now {
			t.Errorf("%d: %q", step.used, open)
		}
	}
	// Not readable is neither an alarm nor an end of it.
	fault = errors.New("state busy")
	none(t, tick(0))
	fault = nil
	none(t, tick(0))
	use[1].Used = 81
	one(t, tick(0), "Job records: 81 % used")
	if v.CanManage = false; n.ui.ledgerPoints(context.Background(), v, now) != nil {
		t.Error("shown without the right")
	}
}

func TestEveryRecordHasAName(t *testing.T) {
	f := newPlanFixture(t, "a")
	use, err := f.store.LedgerUsage(context.Background(), time.Now().UTC())
	if err != nil || len(use) == 0 {
		t.Fatal(err)
	}
	for _, u := range use {
		if ledgerNames[u.Name] == "" || browserEnglish[ledgerNames[u.Name]] == "" {
			t.Error("no name for", u.Name)
		}
	}
}
