package jobs

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ur-backupos/internal/load"
	"ur-backupos/internal/state"
)

// Synthetic owner only: real adapters must recover a durable rejection proof.
type rejectingRestoreAdapter struct {
	*synthetic
	rejected atomic.Bool
	tries    atomic.Int32
}

func (a *rejectingRestoreAdapter) ClaimScope() state.ClaimScope {
	return state.ClaimScope{PolicyIDs: []string{"policy"}, Kinds: []string{"restore"}}
}
func (a *rejectingRestoreAdapter) Execute(context.Context, state.Claim) error {
	a.tries.Add(1)
	a.rejected.Store(true)
	return errors.New("synthetic permanent selection refusal")
}
func (a *rejectingRestoreAdapter) Inspect(ctx context.Context, c state.Claim) (state.Outcome, error) {
	o, err := a.synthetic.Inspect(ctx, c)
	if err == nil && a.rejected.Load() {
		o.Status, o.NotStarted = state.RejectedBeforeStart, true
		o.RejectionDigest = strings.Repeat("a", 64)
	}
	return o, err
}

func TestRunnerPermanentRestoreRejectionNeverDefersOrReexecutes(t *testing.T) {
	for _, historical := range []bool{false, true} {
		t.Run(map[bool]string{false: "after-execute", true: "already-proved"}[historical], func(t *testing.T) {
			s, _ := store(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if err := s.Enqueue(ctx, state.Job{ID: "a-restore", PolicyID: "policy", Kind: "restore"}); err != nil {
				t.Fatal(err)
			}
			adapter := &rejectingRestoreAdapter{synthetic: &synthetic{committed: map[string]string{}}}
			adapter.rejected.Store(historical)
			runner := Runner{Store: s, Adapter: adapter, Workers: 1, OperationTimeout: time.Second}
			done := make(chan error, 1)
			go func() { done <- runner.Run(ctx) }()
			found := false
			until := time.Now().Add(3 * time.Second)
			for time.Now().Before(until) {
				inventory, err := s.Inventory(ctx)
				if err != nil {
					t.Fatal(err)
				}
				for _, job := range inventory {
					if job.ID == "a-restore" && job.State == "failed" {
						found = true
						if job.Attempt != 1 || job.ExecutionID == "" || job.Reference != "" {
							t.Fatal("rejection attempt identity lost")
						}
					}
				}
				if found {
					break
				}
				time.Sleep(5 * time.Millisecond)
			}
			cancel()
			if err := <-done; !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			want := int32(1)
			if historical {
				want = 0
			}
			if !found || adapter.tries.Load() != want {
				t.Fatal("permanent rejection deferred/reexecuted", found, adapter.tries.Load())
			}
			power, err := s.PowerObservation(context.Background(), time.Now().UTC())
			if err != nil || power.Locks != 0 || power.Active != 0 || power.Reconciling != 0 {
				t.Fatal("permanent rejection retained resources", err)
			}
			if _, err := s.ClaimNextObservedScoped(context.Background(), time.Now().UTC(), 1, time.Minute, load.Sample{}, adapter.ClaimScope()); !errors.Is(err, state.ErrNoJob) {
				t.Fatal("permanent restore can be reclaimed", err)
			}
		})
	}
}

type lateRejectingRestoreAdapter struct{ *rejectingRestoreAdapter }

func (a *lateRejectingRestoreAdapter) Execute(ctx context.Context, _ state.Claim) error {
	a.tries.Add(1)
	<-ctx.Done()
	a.rejected.Store(true)
	return ctx.Err()
}

func TestRunnerExpiredOperationKeepsRejectionUnknownWithoutLedgerOrUnlock(t *testing.T) {
	s, _ := store(t)
	ctx := context.Background()
	if err := s.Enqueue(ctx, state.Job{ID: "a-restore", PolicyID: "policy", Kind: "restore"}); err != nil {
		t.Fatal(err)
	}
	a := &lateRejectingRestoreAdapter{&rejectingRestoreAdapter{synthetic: &synthetic{committed: map[string]string{}}}}
	inventory, err := s.Inventory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Recover(ctx, inventory); err != nil {
		t.Fatal(err)
	}
	c, err := s.ClaimNextObservedScoped(ctx, time.Now().UTC(), 1, time.Minute, load.Sample{}, a.ClaimScope())
	if err != nil {
		t.Fatal(err)
	}
	runner := Runner{Store: s, Adapter: a, OperationTimeout: time.Second}
	if err := runner.perform(ctx, c); err != nil {
		t.Fatal("expired rejection must persist unknown", err)
	}
	inventory, err = s.Inventory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, job := range inventory {
		if job.ID == c.ID {
			found = true
			if job.State != "reconciling" || job.Token != "" {
				t.Fatal("expired refusal finalized", job)
			}
		}
	}
	if !found || a.tries.Load() != 1 {
		t.Fatal("native refusal not observed after timeout")
	}
	if _, err := s.RestoreRejectionDigest(ctx, c); err == nil {
		t.Fatal("expired refusal acquired terminal ledger")
	}
	power, err := s.PowerObservation(ctx, time.Now().UTC())
	if err != nil || power.Locks == 0 || power.Reconciling != 1 {
		t.Fatal("expired refusal lost protection", err)
	}
}
