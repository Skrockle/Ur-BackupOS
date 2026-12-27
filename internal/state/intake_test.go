package state

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestIntakeGateStopsNewClaimsButNotExistingOnes(t *testing.T) {
	s, dir := testStore(t)
	seed(t, s)
	ctx := context.Background()
	now := time.Now().UTC()
	if closed, err := IntakeClosed(dir); closed || err != nil {
		t.Fatal(closed, err)
	}
	// The gate is closed from outside while the controller holds the state lock.
	if err := CloseIntake(dir); err != nil {
		t.Fatal(err)
	}
	if err := CloseIntake(dir); err != nil {
		t.Fatal("closing twice", err)
	}
	if _, err := s.ClaimNext(ctx, now, 2, time.Minute); !errors.Is(err, ErrNoJob) {
		t.Fatal("claim handed out while intake is closed", err)
	}
	if n, err := s.ActiveExecutions(ctx); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	if err := OpenIntake(dir); err != nil {
		t.Fatal(err)
	}
	if err := OpenIntake(dir); err != nil {
		t.Fatal("opening twice", err)
	}
	c, err := s.ClaimNext(ctx, now, 2, time.Minute)
	if err != nil || c.ID == "" {
		t.Fatal("no claim after reopening", c, err)
	}
	if n, err := s.ActiveExecutions(ctx); err != nil || n != 1 {
		t.Fatal(n, err)
	}
}

func TestIntakeMarkerThatIsNotAPrivateFileCountsAsClosed(t *testing.T) {
	s, dir := testStore(t)
	seed(t, s)
	if err := os.Mkdir(filepath.Join(dir, intakeMarker), 0700); err != nil {
		t.Fatal(err)
	}
	closed, err := IntakeClosed(dir)
	if !closed || err == nil {
		t.Fatal("directory as marker accepted", closed, err)
	}
	if c, err := s.ClaimNext(context.Background(), time.Now().UTC(), 2, time.Minute); err == nil || !errors.Is(err, ErrNoJob) || !strings.Contains(err.Error(), "intake gate unreadable") || c.ID != "" {
		t.Fatal("a broken marker must stop claims as ErrNoJob with a visible cause", c, err)
	}
}

func TestVerifySnapshotReturnsSchemaAndRejectsGarbage(t *testing.T) {
	s, _ := testStore(t)
	backup := filepath.Join(t.TempDir(), "snap")
	if err := s.Backup(context.Background(), backup); err != nil {
		t.Fatal(err)
	}
	if v, err := VerifySnapshot(context.Background(), backup); err != nil || v != SchemaVersion {
		t.Fatal(v, err)
	}
	bad := filepath.Join(t.TempDir(), "bad")
	if err := os.Mkdir(bad, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bad, "state.db"), []byte("garbage"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifySnapshot(context.Background(), bad); err == nil {
		t.Fatal("garbage accepted")
	}
}

func TestClosedIntakeStillFreesExpiredLeases(t *testing.T) {
	s, dir := testStore(t)
	seed(t, s)
	ctx := context.Background()
	now := time.Now().UTC()
	if _, err := s.ClaimNext(ctx, now, 2, time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := CloseIntake(dir); err != nil {
		t.Fatal(err)
	}
	// The claim's lease ran out (the agent or run died): draining must not hang.
	if _, err := s.ClaimNext(ctx, now.Add(2*time.Minute), 2, time.Minute); !errors.Is(err, ErrNoJob) {
		t.Fatal(err)
	}
	if n, err := s.ActiveExecutions(ctx); err != nil || n != 0 {
		t.Fatal("expired claim still counted as active", n, err)
	}
}

// The pause ends with the process, unlike the marker file: a crash during a
// takeover must not leave an appliance that never runs a job again.
func TestPausedIntakeDrainsAndEndsWithTheProcess(t *testing.T) {
	s, dir := testStore(t)
	seed(t, s)
	ctx := context.Background()
	now := time.Now().UTC()
	running, err := s.ClaimNext(ctx, now, 2, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	s.PauseIntake()
	if idle, err := s.Idle(ctx); err != nil || idle {
		t.Fatal("running execution reported as idle", idle, err)
	}
	if _, err := s.RenewClaim(ctx, running, now, time.Minute); err != nil {
		t.Fatal("pause ended a running execution", err)
	}
	if err := s.Resolve(ctx, running, now, Outcome{JobID: running.ID, ExecutionID: running.ExecutionID, Status: Unknown}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ClaimNext(ctx, now.Add(time.Hour), 2, time.Minute); !errors.Is(err, ErrNoJob) {
		t.Fatal("claim handed out while paused", err)
	}
	if idle, err := s.Idle(ctx); err != nil || !idle {
		t.Fatal("drained state not idle", idle, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	again, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if _, err := again.ClaimNext(ctx, now.Add(time.Hour), 2, time.Minute); err != nil {
		t.Fatal("pause survived the process", err)
	}
}
