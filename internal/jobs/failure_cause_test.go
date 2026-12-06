package jobs

import (
	"context"
	"errors"
	"testing"
	"time"
	"ur-backupos/internal/state"
)

type stagedError struct{}

func (stagedError) Error() string        { return "staged" }
func (stagedError) FailureStage() string { return "root-check" }
func (stagedError) FailureClass() string { return "uncertain" }

type stagedAdapter struct{ *synthetic }

func (a stagedAdapter) Execute(ctx context.Context, c state.Claim) error {
	a.mu.Lock()
	a.unknown = true // the step failed after the native start: state unclear
	a.mu.Unlock()
	return stagedError{}
}

func TestRunnerRecordsBoundedFailureCauseWithoutChangingOutcome(t *testing.T) {
	s, _ := store(t)
	ctx := context.Background()
	claim, err := s.ClaimNext(ctx, time.Now().UTC(), 1, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	// Execute fails with a named step and the native state stays unknown.
	a := stagedAdapter{&synthetic{committed: map[string]string{}, recovered: true}}
	r := Runner{Store: s, Adapter: a, Workers: 1, OperationTimeout: time.Second}
	if err := r.perform(ctx, claim); err != nil {
		t.Fatal(err)
	}
	snap, err := s.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if j := snap.Jobs[0]; j.State != "reconciling" || j.FailureStage != "root-check" || j.FailureClass != "uncertain" {
		t.Fatalf("cause not recorded or outcome changed: %+v", j)
	}
	if stage, class := failureCause(errors.New("x"), "inspect"); stage != "inspect" || class != "other" {
		t.Fatal("fallback cause", stage, class)
	}
	if _, class := failureCause(ErrAdapterFenced, "inspect"); class != "fenced" {
		t.Fatal("fenced class", class)
	}
}
