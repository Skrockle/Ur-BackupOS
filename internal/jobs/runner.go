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

// ScopedAdapter advertises finite executor capabilities, not user permissions.
type ScopedAdapter interface{ ClaimScope() state.ClaimScope }

// ErrPlanFenced is the only recovery error that a Router confines to the
// policies of the reporting adapter. The adapter has completed its whole
// inventory, every record belongs to it, and at least one execution has
// verifiably ended without a complete result. Any other error keeps all closed.
var ErrPlanFenced = errors.New("execution without a result; its plan stays blocked")

// slowRecovery is implemented by a Router that keeps slow plans closed and
// checks them again while the others work. Its claim scope can grow and be
// empty.
type slowRecovery interface {
	ScopedAdapter
	RecoverSlow(context.Context, time.Duration) error
	Held(string) bool
	Slow() []PlanCheck
	Halted() bool
}

// ErrAdapterFenced requires a fresh owner before any further native work.
var ErrAdapterFenced = errors.New("adapter owner fenced; restart and independent recovery required")

var ErrShutdown = errors.New("adapter shutdown unconfirmed; resources remain protected")

// FailureCause is implemented by adapter errors that name the bounded step
// and error class of a failure. The runner records it as display evidence for
// operators (#104); it never changes the outcome or releases resources.
type FailureCause interface {
	FailureStage() string
	FailureClass() string
}

func failureCause(err error, fallback string) (string, string) {
	var cause FailureCause
	if errors.As(err, &cause) {
		return cause.FailureStage(), cause.FailureClass()
	}
	switch {
	case errors.Is(err, ErrAdapterFenced):
		return fallback, "fenced"
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return fallback, "canceled"
	}
	return fallback, "other"
}

// recordFailure stores the bounded cause best effort: a failed write must not
// change the job's durable outcome.
func (r *Runner) recordFailure(ctx context.Context, c state.Claim, err error, fallback string) {
	if err == nil || r.Store == nil {
		return
	}
	stage, class := failureCause(err, fallback)
	persist, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	_ = r.Store.RecordFailure(persist, c, stage, class, time.Now().UTC())
}

type Runner struct {
	Store            *state.Store
	Adapter          Adapter
	Workers          int
	OperationTimeout time.Duration
	LeaseDuration    time.Duration
	RecoveryTimeout  time.Duration
	Load             load.Source
	scope            *state.ClaimScope
	slow             slowRecovery // set while the scope can still change
	started          atomic.Bool
	readyOnce        sync.Once
	ready            chan struct{}
}

// Ready closes only after successful startup inventory and initial planning.
// It is not a product backup-readiness or release signal.
func (r *Runner) Ready() <-chan struct{} {
	r.readyOnce.Do(func() { r.ready = make(chan struct{}) })
	return r.ready
}

// Run can be called once. Fixed workers call adapters directly: a callback
// ignoring cancellation occupies its worker rather than spawning replacements.
// A shutdown deadline reports uncertainty and never releases durable locks.
func (r *Runner) Run(ctx context.Context) error {
	if r.Store == nil || r.Adapter == nil || r.Workers < 1 || r.Workers > 8 || r.OperationTimeout < time.Millisecond || r.OperationTimeout > 7*24*time.Hour || (r.LeaseDuration != 0 && (r.LeaseDuration < time.Second || r.LeaseDuration > 10*time.Minute)) || (r.RecoveryTimeout != 0 && (r.RecoveryTimeout < time.Millisecond || r.RecoveryTimeout > 5*time.Minute)) {
		return errors.New("invalid runner limits")
	}
	if !r.started.CompareAndSwap(false, true) {
		return errors.New("runner already started")
	}
	if scoped, ok := r.Adapter.(ScopedAdapter); ok {
		scope := scoped.ClaimScope()
		if err := scope.Validate(); err != nil {
			return err
		}
		scope = scope.Clone()
		r.scope = &scope
	}
	if r.Load == nil {
		r.Load = load.NewHostSource()
	}
	listing, listed := context.WithTimeout(ctx, r.recoveryDuration())
	inventory, err := r.Store.Inventory(state.Patient(listing))
	listed()
	if err != nil {
		return err
	}
	recoveryCtx, cancelRecovery := context.WithTimeout(ctx, r.recoveryDuration())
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
	if scoped, ok := r.Adapter.(ScopedAdapter); ok {
		// Recovery may have fenced plans; their jobs must not be claimed.
		scope := scoped.ClaimScope()
		slow, ok := r.Adapter.(slowRecovery)
		if ok && len(slow.Slow()) > 0 {
			r.slow = slow
		} else if err = scope.Validate(); err != nil {
			return err
		}
		scope = scope.Clone()
		r.scope = &scope
	}
	if err = r.planDue(ctx); err != nil {
		return err
	}
	r.Ready()
	close(r.ready)
	workCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	failures := make(chan error, r.Workers+2)
	var workers, claiming sync.WaitGroup
	claiming.Add(r.Workers)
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
				if e := r.planDue(workCtx); e != nil {
					if workCtx.Err() == nil {
						failures <- e
						cancel()
					}
					return
				}
			}
		}
	}()
	if r.slow != nil {
		workers.Add(1)
		go func() {
			defer workers.Done()
			if e := r.slow.RecoverSlow(workCtx, r.recoveryDuration()); e != nil && workCtx.Err() == nil {
				// The workers claim nothing more. A running job may end, so
				// that a restore of another plan keeps its result.
				failures <- errors.New("backend inventory failed; execution blocked")
				claiming.Wait()
				cancel()
			}
		}()
	}
	for n := 0; n < r.Workers; n++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			defer claiming.Done()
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
		scope := r.scope
		if r.slow != nil {
			if r.slow.Halted() {
				return nil
			}
			current := r.slow.ClaimScope()
			if len(current.PolicyIDs) == 0 {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-ticker.C:
					continue
				}
			}
			scope = &current
		}
		sample, _ := r.Load.Sample(ctx)
		claim, err := r.claimNext(ctx, sample, scope)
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

func (r *Runner) claimDuration() time.Duration {
	if r.LeaseDuration != 0 {
		return r.LeaseDuration
	}
	duration := r.OperationTimeout + time.Second
	if duration > time.Minute {
		duration = time.Minute
	}
	return duration
}

// planDue waits longer for a busy state than one ordinary access: its failure
// ends all jobs.
func (r *Runner) planDue(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, max(r.recoveryDuration(), state.TransactionTime(ctx)))
	defer cancel()
	return r.Store.PlanDue(state.Patient(ctx), time.Now().UTC())
}

// claimNext waits longer for the same reason. Half the lease stays for the
// claimed job.
func (r *Runner) claimNext(ctx context.Context, sample load.Sample, scope *state.ClaimScope) (state.Claim, error) {
	at := time.Now().UTC()
	ctx, cancel := context.WithTimeout(ctx, max(min(r.claimDuration()/2, 30*time.Second), state.TransactionTime(ctx)))
	defer cancel()
	ctx = state.Patient(ctx)
	if scope != nil {
		return r.Store.ClaimNextObservedScoped(ctx, at, r.Workers, r.claimDuration(), sample, *scope)
	}
	return r.Store.ClaimNextObserved(ctx, at, r.Workers, r.claimDuration(), sample)
}

func (r *Runner) recoveryDuration() time.Duration {
	if r.RecoveryTimeout != 0 {
		return r.RecoveryTimeout
	}
	if r.OperationTimeout < 30*time.Second {
		return r.OperationTimeout
	}
	return 30 * time.Second
}

// renewWhile cannot spawn new adapter work. Failure only cancels the current
// operation. Joining it before Resolve prevents a late write after completion.
func (r *Runner) renewWhile(ctx context.Context, c state.Claim, cancelOperation context.CancelFunc) func() error {
	renewCtx, cancelRenew := context.WithCancel(ctx)
	stop := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		ticker := time.NewTicker(r.claimDuration() / 3)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				done <- nil
				return
			case <-renewCtx.Done():
				done <- nil
				return
			case <-ticker.C:
				if _, err := r.Store.RenewClaim(renewCtx, c, time.Now().UTC(), r.claimDuration()); err != nil {
					select {
					case <-stop:
						done <- nil
						return
					default:
					}
					cancelOperation()
					done <- err
					return
				}
			}
		}
	}()
	return func() error { close(stop); cancelRenew(); return <-done }
}

func (r *Runner) perform(ctx context.Context, c state.Claim) error {
	operation, cancel := context.WithTimeout(ctx, r.OperationTimeout)
	defer cancel()
	stopRenew := r.renewWhile(operation, c, cancel)
	var once sync.Once
	var renewalError error
	join := func() { once.Do(func() { renewalError = stopRenew() }) }
	defer join()
	observation, err := r.Adapter.Inspect(operation, c)
	deferred := false
	// Reconciliation inspects only. Absence must finish a durable safe retry
	// transition before another execution can be authorized.
	if err == nil && !c.Reconciling && observation.JobID == c.ID && observation.ExecutionID == c.ExecutionID && observation.Status == state.Absent && observation.Quiescent && operation.Err() == nil {
		sample := load.Sample{}
		if r.Load != nil {
			sample, _ = r.Load.Sample(operation)
		}
		permitted, e := r.Store.ExecutionPermitted(operation, c, time.Now().UTC(), sample)
		if e != nil {
			err = e
		} else if !permitted {
			deferred = true
		} else {
			if execErr := r.Adapter.Execute(operation, c); execErr != nil {
				r.recordFailure(ctx, c, execErr, "execute")
			}
			observation, err = r.Adapter.Inspect(operation, c)
		}
	}
	if err == nil && !c.Reconciling && observation.Status == state.Absent && observation.Quiescent && observation.NotStarted {
		deferred = true
	}
	fenced := errors.Is(err, ErrAdapterFenced)
	r.recordFailure(ctx, c, err, "inspect")
	join()
	if renewalError != nil {
		err = renewalError
	}
	persist, cancelPersist := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancelPersist()
	if deferred && err == nil && operation.Err() == nil {
		return r.Store.DeferUnstarted(persist, c, time.Now().UTC(), observation)
	}
	if err != nil {
		observation = state.Outcome{JobID: c.ID, ExecutionID: c.ExecutionID, Status: state.Unknown}
	} else if operation.Err() != nil {
		// Keep a trusted commit reference, but never release resources until a fresh
		// owner confirms actual process/helper quiescence after cancellation.
		observation.Quiescent = false
		observation.NotStarted = false
		if observation.Status == state.RejectedBeforeStart {
			observation.Status = state.Unknown
			observation.RejectionDigest = ""
		}
	}
	if err := r.Store.Resolve(persist, c, time.Now().UTC(), observation); err != nil {
		return err
	}
	if fenced {
		return ErrShutdown
	}
	return nil
}
