package state

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPowerObservationDoesNotConsumeScheduleOrReleaseClaim(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	seed(t, s)
	ctx := context.Background()
	now := time.Now().UTC()
	claim := mustClaim(t, s, now)
	if err := s.CreateSchedule(ctx, Schedule{ID: "schedule", PolicyID: "daily", Zone: "UTC", Hour: 23}); err != nil {
		t.Fatal(err)
	}
	before, _ := s.Inventory(ctx)
	o, err := s.PowerObservation(ctx, now)
	if err != nil || o.Active != 1 || o.Locks == 0 || o.NextWorkAt == nil {
		t.Fatal("missing active work", err)
	}
	after, _ := s.Inventory(ctx)
	if len(before) != len(after) || after[0].Token != claim.Token {
		t.Fatal("preview changed claim")
	}
	var watermark string
	if err := s.db.QueryRow("SELECT last_date FROM schedules WHERE id='schedule'").Scan(&watermark); err != nil || watermark != "" {
		t.Fatal("preview consumed daily schedule")
	}
}

func TestInspectionPreservesRunningTokenAndRejectsWrites(t *testing.T) {
	s, dir := testStore(t)
	seed(t, s)
	ctx := context.Background()
	now := time.Now().UTC()
	claim := mustClaim(t, s, now)
	s.Close()
	before, err := os.ReadFile(filepath.Join(dir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	inspect, err := OpenInspection(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	inventory, err := inspect.Inventory(ctx)
	if err != nil || len(inventory) != 1 || inventory[0].Token != claim.Token || inventory[0].State != "running" {
		t.Fatal("inspection fenced or changed running execution", err)
	}
	if err = inspect.CreateTarget(ctx, Target{ID: "forbidden", Kind: "local"}); err == nil {
		t.Fatal("read-only inspection wrote metadata")
	}
	if other, err := Open(ctx, dir); err == nil {
		other.Close()
		t.Fatal("inspection lost exclusive controller lock")
	}
	if _, err = inspect.PowerObservation(ctx, now); err != nil {
		t.Fatal(err)
	}
	if err = inspect.Close(); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(filepath.Join(dir, "state.db"))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("inspection changed original database bytes", err)
	}
}

func TestPowerSchedulesUseSameDSTAndOverdueContract(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	seed(t, s)
	ctx := context.Background()
	if _, err := s.db.Exec("DELETE FROM job_runs; DELETE FROM jobs"); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateSchedule(ctx, Schedule{ID: "dst", PolicyID: "daily", Zone: "Europe/Berlin", Hour: 2, Minute: 30}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		now, mark, want string
		inconsistent    bool
	}{
		{"2026-03-28T12:00:00Z", "2026-03-28", "2026-03-29T01:00:00Z", false},
		{"2026-10-24T12:00:00Z", "2026-10-24", "2026-10-25T00:30:00Z", false},
		{"2026-10-25T01:00:00Z", "2026-10-24", "2026-10-25T00:30:00Z", false},
		{"2026-10-25T01:00:00Z", "2026-10-25", "2026-10-26T01:30:00Z", false},
		{"2026-10-24T12:00:00Z", "2026-10-25", "", true},
	} {
		if _, err := s.db.Exec("UPDATE schedules SET last_date=?", tc.mark); err != nil {
			t.Fatal(err)
		}
		now, _ := time.Parse(time.RFC3339, tc.now)
		o, err := s.PowerObservation(ctx, now)
		if err != nil {
			t.Fatal(err)
		}
		if o.ScheduleClockInvalid != tc.inconsistent {
			t.Fatal("clock rollback hidden")
		}
		if tc.want != "" && (o.NextWorkAt == nil || o.NextWorkAt.Format(time.RFC3339) != tc.want) {
			t.Fatal("wrong next work across DST", tc.now, o.NextWorkAt)
		}
		var mark string
		if err := s.db.QueryRow("SELECT last_date FROM schedules").Scan(&mark); err != nil || mark != tc.mark {
			t.Fatal("preview changed schedule watermark")
		}
	}
}
