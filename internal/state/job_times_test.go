package state

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

// A job gets a finish time only when the backend-confirmed outcome ends it;
// a non-quiescent observation or a retry leaves no time behind.
func TestJobTimeRecordedOnlyForConfirmedTerminalState(t *testing.T) {
	s, _ := testStore(t)
	seed(t, s)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	if err := s.Enqueue(ctx, Job{ID: "job-1", PolicyID: "daily"}); err != nil {
		t.Fatal(err)
	}
	c := mustClaim(t, s, now)
	if err := s.Resolve(ctx, c, now, Outcome{JobID: c.ID, ExecutionID: c.ExecutionID, Status: Committed, Reference: "point-1"}); err != nil {
		t.Fatal(err)
	}
	snap, err := s.Snapshot(ctx)
	if err != nil || len(snap.Jobs) != 1 || snap.Jobs[0].FinishedAt != 0 {
		t.Fatalf("unconfirmed outcome got a finish time: %+v %v", snap.Jobs, err)
	}
	c = mustClaim(t, s, now.Add(time.Minute))
	if err = s.Resolve(ctx, c, now.Add(time.Minute), Outcome{JobID: c.ID, ExecutionID: c.ExecutionID, Status: Committed, Reference: "point-1", Quiescent: true}); err != nil {
		t.Fatal(err)
	}
	snap, err = s.Snapshot(ctx)
	if err != nil || snap.Jobs[0].State != "succeeded" || snap.Jobs[0].FinishedAt != now.Add(time.Minute).Unix() {
		t.Fatalf("confirmed finish not recorded: %+v %v", snap.Jobs, err)
	}
}

// Schema 18 to 19 is explicit, keeps every job, invents no time and leaves a
// verified copy at the old schema.
func TestJobTimesSchemaEighteenMigrationKeepsJobsWithoutInventingTimes(t *testing.T) {
	s, dir := testStore(t)
	seed(t, s)
	ctx := context.Background()
	if err := s.Enqueue(ctx, Job{ID: "job-1", PolicyID: "daily"}); err != nil {
		t.Fatal(err)
	}
	before, _ := s.Snapshot(ctx)
	makeSchemaTwentyOne(t, s)
	for _, q := range []string{"DROP TABLE console_accounts", "DROP TABLE job_failures", "DROP TABLE restore_abandons", "DROP TABLE job_times", "PRAGMA user_version=18"} {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()
	if cur, err := Open(ctx, dir); err == nil {
		cur.Close()
		t.Fatal("silently opened old schema")
	}
	copyPath := filepath.Join(t.TempDir(), "before-nineteen")
	if err := Migrate(ctx, dir, copyPath); err != nil {
		t.Fatal(err)
	}
	old, err := openVersion(ctx, copyPath, false, 18)
	if err != nil {
		t.Fatal("unverified copy", err)
	}
	old.Close()
	m, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	after, err := m.Snapshot(ctx)
	if err != nil || len(after.Jobs) != 1 || after.Jobs[0] != before.Jobs[0] || after.Jobs[0].FinishedAt != 0 {
		t.Fatalf("migration changed jobs: %+v %v", after.Jobs, err)
	}
}
