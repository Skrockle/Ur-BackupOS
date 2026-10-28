// Package jobs coordinates trusted native adapters through the common durable
// state machine. No productive engine is registered by the server yet.
package jobs

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"
	"ur-backupos/internal/load"
	"ur-backupos/internal/state"
)

// Adapter must inspect native durable records and native process/locks, not
// translate an agent exit code into an Outcome. Recover must inventory ALL
// relevant repositories and source operations, including unknown operations
// missing from a restored controller database. Such conflicts must block.
// Every method must honor cancellation; process/helper termination and actual
// quiescence require independent adapter qualification (AP04/AP05).
// Execute must recheck Claim.StartBefore at the actual native launch boundary;
// this deadline restricts starts, not the duration of an already running job.
type Adapter interface {
	Recover(context.Context, []state.Claim) error
	Inspect(context.Context, state.Claim) (state.Outcome, error)
	Execute(context.Context, state.Claim) error
}

var ErrShutdown = errors.New("adapter shutdown unconfirmed; resources remain protected")

type Runner struct {
	Store            *state.Store
	Adapter          Adapter
	Workers          int
	OperationTimeout time.Duration
	Load             load.Source
	started          atomic.Bool
}

// Run can be called once. Fixed workers call adapters directly: a callback
// ignoring cancellation occupies its worker rather than spawning replacements.
// A shutdown deadline reports uncertainty and never releases durable locks.
func (r *Runner) Run(ctx context.Context) error {
	if r.Store == nil || r.Adapter == nil || r.Workers < 1 || r.Workers > 8 || r.OperationTimeout < time.Millisecond || r.OperationTimeout > 9*time.Minute {
		return errors.New("invalid runner limits")
	}
	if !r.started.CompareAndSwap(false, true) {
		return errors.New("runner already started")
	}
	if r.Load == nil {
		r.Load = load.NewHostSource()
	}
	inventory, err := r.Store.Inventory(ctx)
	if err != nil {
		return err
	}
	recoveryCtx, cancelRecovery := context.WithTimeout(ctx, r.OperationTimeout)
	recovered := make(chan error, 1)
	go func() { recovered <- r.Adapter.Recover(recoveryCtx, inventory) }()
	select {
	case err = <-recovered:
		cancelRecovery()
		if err != nil {
			return errors.New("backend inventory failed; execution blocked")
		}
	case <-recoveryCtx.Done():
		cancelRecovery()
		return ErrShutdown
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = r.Store.PlanDue(ctx, time.Now().UTC()); err != nil {
		return err
	}
	workCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	failures := make(chan error, r.Workers+1)
	var workers sync.WaitGroup
	workers.Add(1)
	go func() {
		defer workers.Done()
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-workCtx.Done():
				return
			case <-ticker.C:
				if e := r.Store.PlanDue(workCtx, time.Now().UTC()); e != nil {
					if workCtx.Err() == nil {
						failures <- e
						cancel()
					}
					return
				}
			}
		}
	}()
	for n := 0; n < r.Workers; n++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			if e := r.worker(workCtx); e != nil && workCtx.Err() == nil {
				failures <- e
				cancel()
			}
		}()
	}
	done := make(chan struct{})
	go func() { workers.Wait(); close(done) }()
	select {
	case <-done:
		select {
		case err = <-failures:
			return err
		default:
			return ctx.Err()
		}
	case <-workCtx.Done():
		timer := time.NewTimer(time.Second)
		defer timer.Stop()
		select {
		case <-done:
			select {
			case err = <-failures:
				return err
			default:
				return ctx.Err()
			}
		case <-timer.C:
			return ErrShutdown
		}
	}
}

func (r *Runner) worker(ctx context.Context) error {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		sample, _ := r.Load.Sample(ctx)
		claim, err := r.Store.ClaimNextObserved(ctx, time.Now().UTC(), r.Workers, r.OperationTimeout+time.Second, sample)
		if errors.Is(err, state.ErrNoJob) {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-ticker.C:
				continue
			}
		}
		if err != nil {
			return err
		}
		if err = r.perform(ctx, claim); err != nil {
			return err
		}
	}
}

func (r *Runner) perform(ctx context.Context, c state.Claim) error {
	operation, cancel := context.WithTimeout(ctx, r.OperationTimeout)
	defer cancel()
	observation, err := r.Adapter.Inspect(operation, c)
	// An existing execution is inspected only. Absence must first complete a
	// durable safe retry transition; it does not reauthorize that old execution.
	if err == nil && !c.Reconciling && observation.JobID == c.ID && observation.ExecutionID == c.ExecutionID && observation.Status == state.Absent && observation.Quiescent && operation.Err() == nil {
		sample := load.Sample{}
		if r.Load != nil {
			sample, _ = r.Load.Sample(operation)
		}
		permitted, e := r.Store.ExecutionPermitted(operation, c, time.Now().UTC(), sample)
		if e != nil {
			observation = state.Outcome{JobID: c.ID, ExecutionID: c.ExecutionID, Status: state.Unknown}
			return r.Store.Resolve(context.WithoutCancel(ctx), c, time.Now().UTC(), observation)
		}
		if !permitted {
			return r.Store.DeferUnstarted(context.WithoutCancel(ctx), c, time.Now().UTC(), observation)
		}
		_ = r.Adapter.Execute(operation, c)
		observation, err = r.Adapter.Inspect(operation, c)
	}
	if err != nil {
		observation = state.Outcome{JobID: c.ID, ExecutionID: c.ExecutionID, Status: state.Unknown}
	} else if operation.Err() != nil {
		// Preserve a trusted commit reference across timeout, while withholding
		// completion/unlock until a new claim confirms the operation is quiet.
		observation.Quiescent = false
	}
	// Preserve uncertainty even if the parent was cancelled. A bounded local
	// transaction is allowed to finish; no adapter callback runs in this context.
	persist, cancelPersist := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancelPersist()
	return r.Store.Resolve(persist, c, time.Now().UTC(), observation)
}
