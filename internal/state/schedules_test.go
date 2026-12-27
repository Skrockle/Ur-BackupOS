package state

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestDailyDSTAndBoundedCatchup(t *testing.T) {
	for _, tc := range []struct{ date, want string }{{"2026-03-29", "2026-03-29T01:00:00Z"}, {"2026-10-25", "2026-10-25T00:30:00Z"}, {"2026-10-24", "2026-10-24T00:30:00Z"}} {
		s := Schedule{ID: "daily", PolicyID: "policy", Zone: "Europe/Berlin", Hour: 2, Minute: 30}
		got, err := s.DueOn(tc.date)
		if err != nil || got.Format(time.RFC3339) != tc.want {
			t.Fatalf("%s: %s %v", tc.date, got, err)
		}
	}
	s, _ := testStore(t)
	seed(t, s)
	ctx := context.Background()
	if err := s.CreateSchedule(ctx, Schedule{ID: "daily", PolicyID: "daily", Zone: "Europe/Berlin", Hour: 2, Minute: 30}); err != nil {
		t.Fatal(err)
	}
	for _, date := range []string{"2026-10-25T00:30:00Z", "2026-10-25T01:30:00Z", "2026-10-25T00:30:00Z"} {
		now, _ := time.Parse(time.RFC3339, date)
		if err := s.PlanDue(ctx, now); err != nil {
			t.Fatal(err)
		}
	}
	snap, err := s.Snapshot(ctx)
	if err != nil || len(snap.Jobs) != 2 {
		t.Fatal("DST/rollback duplicated job", err, len(snap.Jobs))
	}
	future, _ := time.Parse(time.RFC3339, "2027-04-10T00:45:00Z")
	if err := s.PlanDue(ctx, future); err != nil {
		t.Fatal(err)
	}
	snap, _ = s.Snapshot(ctx)
	if len(snap.Jobs) != 3 {
		t.Fatal("unbounded catchup", len(snap.Jobs))
	}
	if err := s.CreateSchedule(ctx, Schedule{ID: "bad", PolicyID: "daily", Zone: "../../etc/passwd"}); err == nil {
		t.Fatal("unsafe zone accepted")
	}
	if err := s.CreateSchedule(ctx, Schedule{ID: "bad", PolicyID: "daily", Zone: "Local"}); err == nil {
		t.Fatal("host-dependent zone accepted")
	}
}

func TestScheduleWatermarkSurvivesRestartAndCapacityFailure(t *testing.T) {
	lowLedgers(t)
	s, dir := testStore(t)
	seed(t, s)
	ctx := context.Background()
	now, _ := time.Parse(time.RFC3339, "2026-03-29T01:01:00Z")
	if err := s.CreateSchedule(ctx, Schedule{ID: "daily", PolicyID: "daily", Zone: "Europe/Berlin", Hour: 2, Minute: 30}); err != nil {
		t.Fatal(err)
	}
	if err := s.PlanDue(ctx, now); err != nil {
		t.Fatal(err)
	}
	s.Close()
	reopened, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if err = reopened.PlanDue(ctx, now); err != nil {
		t.Fatal(err)
	}
	snap, err := reopened.Snapshot(ctx)
	if err != nil || len(snap.Jobs) != 2 {
		t.Fatal("restart duplicated day", err)
	}
	for n := 1; n < 64; n++ {
		if err = reopened.CreateSchedule(ctx, Schedule{ID: fmt.Sprintf("s-%d", n), PolicyID: "daily", Zone: "UTC"}); err != nil {
			t.Fatal(err)
		}
	}
	if err = reopened.CreateSchedule(ctx, Schedule{ID: "overflow", PolicyID: "daily", Zone: "UTC"}); err == nil {
		t.Fatal("schedule cap bypassed")
	}
	// Fill the queue without advancing any schedule watermark. Transactional
	// scheduling must not consume a calendar day when insertion fails.
	if _, err = reopened.db.Exec(`WITH RECURSIVE n(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM n WHERE x<4094) INSERT INTO jobs(id,policy_id,state) SELECT 'full-'||x,'daily','queued' FROM n`); err != nil {
		t.Fatal(err)
	}
	if _, err = reopened.db.Exec("INSERT INTO job_runs(job_id,kind,state) SELECT id,'backup','queued' FROM jobs WHERE id LIKE 'full-%'"); err != nil {
		t.Fatal(err)
	}
	if err = reopened.PlanDue(ctx, now.AddDate(0, 0, 1)); err == nil {
		t.Fatal("full scheduler did not fail")
	}
	var mark string
	if err = reopened.db.QueryRow("SELECT last_date FROM schedules WHERE id='daily'").Scan(&mark); err != nil || mark != "2026-03-29" {
		t.Fatal("failed schedule advanced watermark", mark, err)
	}
}
