package state

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// reconcilingRestore claims the fixture restore and leaves it reconciling
// with an expired lease, as after an aborted execution.
func reconcilingRestore(t *testing.T) (*Store, string, Claim) {
	t.Helper()
	s, dir, r, b := restoreRequestFixture(t)
	ctx := context.Background()
	if err := s.CreateRestoreRequest(ctx, LocalVaultCaller(), r, b); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	c, err := s.ClaimNext(ctx, now, 1, time.Minute)
	if err != nil || c.ID != r.ID {
		t.Fatal("restore claim", err)
	}
	if err := s.Resolve(ctx, c, now, Outcome{JobID: c.ID, ExecutionID: c.ExecutionID, Status: Unknown}); err != nil {
		t.Fatal(err)
	}
	return s, dir, c
}

func jobByID(t *testing.T, s *Store, id string) Job {
	t.Helper()
	snap, err := s.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, j := range snap.Jobs {
		if j.ID == id {
			return j
		}
	}
	t.Fatal("job missing", id)
	return Job{}
}

func TestRecordFailureIsBoundedAndBoundToCurrentExecution(t *testing.T) {
	s, _, c := reconcilingRestore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	for _, bad := range [][2]string{{"free text", "uncertain"}, {"process", "/etc/passwd"}, {"", ""}} {
		if s.RecordFailure(ctx, c, bad[0], bad[1], now) == nil {
			t.Fatal("unbounded cause accepted", bad)
		}
	}
	foreign := c
	foreign.ExecutionID = strings.Repeat("b", 32)
	if s.RecordFailure(ctx, foreign, "process", "uncertain", now) == nil {
		t.Fatal("foreign execution recorded")
	}
	if err := s.RecordFailure(ctx, c, "root-check", "uncertain", now); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordFailure(ctx, c, "evidence", "fenced", now); err != nil {
		t.Fatal("latest cause must replace", err)
	}
	if j := jobByID(t, s, c.ID); j.FailureStage != "evidence" || j.FailureClass != "fenced" || j.State != "reconciling" {
		t.Fatal("cause not shown or state changed", j)
	}
}

func TestAbandonRestoreClosesReconcilingExecutionOnce(t *testing.T) {
	s, dir, c := reconcilingRestore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	if _, err := s.AbandonRestore(ctx, c.ID, strings.Repeat("c", 32), "lab abort", now); !errors.Is(err, ErrAbandonRefused) {
		t.Fatal("wrong execution accepted", err)
	}
	for _, reason := range []string{"", " padded", "line\nbreak", strings.Repeat("x", 201)} {
		if _, err := s.AbandonRestore(ctx, c.ID, c.ExecutionID, reason, now); err == nil {
			t.Fatal("bad reason accepted", reason)
		}
	}
	got, err := s.AbandonRestore(ctx, c.ID, c.ExecutionID, "lab abort after root check", now)
	if err != nil || got.Already || got.DestinationID != "restore-volume" || got.PolicyID != "daily" {
		t.Fatal("abandon", got, err)
	}
	var locks int
	if err := s.db.QueryRow("SELECT count(*) FROM job_locks WHERE job_id=?", c.ID).Scan(&locks); err != nil || locks != 0 {
		t.Fatal("locks kept", err)
	}
	again, err := s.AbandonRestore(ctx, c.ID, c.ExecutionID, "second run", now)
	if err != nil || !again.Already {
		t.Fatal("repeat must report already", again, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, dir)
	if err != nil {
		t.Fatal("abandoned state must reopen", err)
	}
	defer reopened.Close()
	if j := jobByID(t, reopened, c.ID); j.State != "failed" || !j.Abandoned || j.FinishedAt == 0 {
		t.Fatal("abandon not durable", j)
	}
	if next, err := reopened.ClaimNext(ctx, now.Add(time.Minute), 1, time.Minute); err == nil && next.ID == c.ID {
		t.Fatal("abandoned restore retried")
	}
	if known, err := reopened.ExecutionKnown(ctx, c.ExecutionID); err != nil || !known {
		t.Fatal("execution must stay known", err)
	}
}

func TestAbandonRestoreRefusesLiveLeaseAndOtherKinds(t *testing.T) {
	s, _, r, b := restoreRequestFixture(t)
	ctx := context.Background()
	if err := s.CreateRestoreRequest(ctx, LocalVaultCaller(), r, b); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	c, err := s.ClaimNext(ctx, now, 1, 10*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AbandonRestore(ctx, c.ID, c.ExecutionID, "live", now); !errors.Is(err, ErrAbandonRefused) {
		t.Fatal("live lease abandoned", err)
	}
	// Once the lease has expired the same running execution may be closed.
	if _, err := s.AbandonRestore(ctx, c.ID, c.ExecutionID, "expired", now.Add(2*time.Hour)); err != nil {
		t.Fatal("expired lease refused", err)
	}
	if _, err := s.AbandonRestore(ctx, r.PointJobID, c.ExecutionID, "backup", now); !errors.Is(err, ErrAbandonRefused) {
		t.Fatal("backup job abandoned", err)
	}
}
