package jobs

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"sort"
	"sync"
	"sync/atomic"
	"time"
	"ur-backupos/internal/state"
)

var ErrRouting = errors.New("adapter routing unavailable; execution remains blocked")

// Router composes trusted adapters behind one Runner admission and recovery
// barrier. It never turns wire observations into trusted completion evidence.
// Each child must inventory all of its native resources, not only known claims.
// Construct it before use; configuration and child lifetimes remain caller-owned.
type Router struct {
	children []Adapter
	policies map[string]int
	kinds    map[string]bool
	scope    state.ClaimScope
	agent    map[string]bool // policies whose backups another owner executes
	phase    atomic.Uint32   // 0: new, 1: recovery started/failed, 2: complete
	retry    []time.Duration // pauses before each new check of a slow child
	mu       sync.Mutex
	closed   map[int]planState // children that stay closed although phase is 2
	halted   bool              // a later check found damage: nothing starts
	batches  [][]state.Claim   // the history of each child at the start
	retrying atomic.Bool

	refused   error // the finding that closed everything, and its child
	refusedBy int
}

// planState says why one child is closed while the others work.
type planState uint8

const (
	planFenced   planState = iota + 1 // an execution without a result
	planSlow                          // out of time, will be checked again
	planTooSlow                       // out of time in every check
	planDamaged                       // any other finding; closes all children
	recoverShare = 10                 // one part in ten of the time is kept back
)

// PlanCheck is what the owner of the console may show about a slow plan.
type PlanCheck struct {
	PolicyID string
	Final    bool // no further check before the next start
}

// NewRouter requires disjoint policies and identical kind sets. ClaimScope is a
// Cartesian product: combining different kind sets would advertise capabilities
// that no child implements. No configuration is dynamically refreshed.
func NewRouter(children ...Adapter) (*Router, error) {
	if len(children) < 1 || len(children) > 8 {
		return nil, ErrRouting
	}
	r := &Router{children: append([]Adapter(nil), children...), policies: map[string]int{}, kinds: map[string]bool{}, agent: map[string]bool{}}
	restrictedRestores := false
	for i, child := range children {
		if child == nil {
			return nil, ErrRouting
		}
		v := reflect.ValueOf(child)
		switch v.Kind() {
		case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
			if v.IsNil() {
				return nil, ErrRouting
			}
		}
		scoped, ok := child.(ScopedAdapter)
		if !ok {
			return nil, ErrRouting
		}
		scope := scoped.ClaimScope()
		if scope.Validate() != nil {
			return nil, ErrRouting
		}
		scope = scope.Clone()
		if i == 0 {
			restrictedRestores = len(scope.Restores) != 0
		} else if restrictedRestores != (len(scope.Restores) != 0) {
			return nil, ErrRouting
		}
		r.scope.Restores = append(r.scope.Restores, scope.Restores...)
		r.scope.Catalogs = append(r.scope.Catalogs, scope.Catalogs...)
		r.scope.RestoreOnly = append(r.scope.RestoreOnly, scope.RestoreOnly...)
		r.AgentPolicies(scope.RestoreOnly...)
		if i == 0 {
			for _, kind := range scope.Kinds {
				r.kinds[kind] = true
			}
		} else {
			if len(scope.Kinds) != len(r.kinds) {
				return nil, ErrRouting
			}
			for _, kind := range scope.Kinds {
				if !r.kinds[kind] {
					return nil, ErrRouting
				}
			}
		}
		for _, id := range scope.PolicyIDs {
			if _, exists := r.policies[id]; exists {
				return nil, ErrRouting
			}
			r.policies[id] = i
		}
	}
	for id := range r.policies {
		r.scope.PolicyIDs = append(r.scope.PolicyIDs, id)
	}
	for kind := range r.kinds {
		r.scope.Kinds = append(r.scope.Kinds, kind)
	}
	sort.Strings(r.scope.PolicyIDs)
	sort.Strings(r.scope.Kinds)
	sort.Strings(r.scope.RestoreOnly)
	sort.Slice(r.scope.Restores, func(i, j int) bool {
		a, b := r.scope.Restores[i], r.scope.Restores[j]
		if a.PolicyID == b.PolicyID {
			return a.DestinationID < b.DestinationID
		}
		return a.PolicyID < b.PolicyID
	})
	sort.Slice(r.scope.Catalogs, func(i, j int) bool {
		a, b := r.scope.Catalogs[i], r.scope.Catalogs[j]
		if a.PolicyID == b.PolicyID {
			return a.DestinationID < b.DestinationID
		}
		return a.PolicyID < b.PolicyID
	})
	if r.scope.Validate() != nil {
		return nil, ErrRouting
	}
	return r, nil
}

// AgentPolicies names policies whose backups the agent dispatch owner executes.
// Their unfinished backups are no inventory conflict of this router; an
// unfinished restore without an adapter stays one. Call it before Recover.
func (r *Router) AgentPolicies(ids ...string) {
	for _, id := range ids {
		r.agent[id] = true
	}
}

// RetrySlow lets a child that ran out of time keep only its own policies
// closed, and check it again after each pause (docs/architecture/
// 2026-12-27-plan-recovery-limits.md). Call it before Recover.
func (r *Router) RetrySlow(pauses ...time.Duration) {
	r.retry = append([]time.Duration(nil), pauses...)
}

// ClaimScope omits the policies of closed children once recovery is complete.
// It has no policy left when all of them are closed.
func (r *Router) ClaimScope() state.ClaimScope {
	scope := r.scope.Clone()
	if r.phase.Load() != 2 {
		return scope
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.closed) == 0 && !r.halted {
		return scope
	}
	fenced := func(id string) bool { return r.halted || r.closed[r.policies[id]] != 0 }
	scope.PolicyIDs = slices.DeleteFunc(scope.PolicyIDs, fenced)
	scope.RestoreOnly = slices.DeleteFunc(scope.RestoreOnly, fenced)
	scope.Restores = slices.DeleteFunc(scope.Restores, func(c state.RestoreClaimCapability) bool { return fenced(c.PolicyID) })
	scope.Catalogs = slices.DeleteFunc(scope.Catalogs, func(c state.CatalogClaimCapability) bool { return fenced(c.PolicyID) })
	return scope
}

// Held reports whether nothing at all may run for a policy: its check ran out
// of time, or a later check found damage. A plan with an unresolved execution
// is not held here; its durable locks protect it.
func (r *Router) Held(policy string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	i, ok := r.policies[policy]
	return r.halted || ok && r.closed[i] >= planSlow
}

// Fenced reports whether the check of a policy ended with ErrPlanFenced: its
// records are complete, its process has ended and this router runs nothing for
// it. It also answers when all plans are fenced and the router stays closed.
func (r *Router) Fenced(policy string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	i, ok := r.policies[policy]
	return ok && r.closed[i] == planFenced && !r.halted
}

// Halted reports that a later check found damage or a contradiction.
func (r *Router) Halted() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.halted
}

// Slow lists the policies whose check ran out of time.
func (r *Router) Slow() []PlanCheck {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []PlanCheck
	for _, id := range r.scope.PolicyIDs {
		if s := r.closed[r.policies[id]]; s >= planSlow {
			out = append(out, PlanCheck{id, s == planTooSlow})
		}
	}
	return out
}

// maxInventory is the number of jobs the state holds.
const maxInventory = 65536

// Recover can run once. A partial failure cannot be retried on the same router;
// already recovered children must not be mistaken for a globally safe inventory.
// A child that returns ErrPlanFenced keeps only its own policies closed. With
// RetrySlow the same holds for a child that runs out of its share of the time;
// RecoverSlow checks it again.
func (r *Router) Recover(ctx context.Context, inventory []state.Claim) error {
	if !r.phase.CompareAndSwap(0, 1) || len(inventory) > maxInventory {
		return ErrRouting
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	batches := make([][]state.Claim, len(r.children))
	closed := map[int]planState{}
	seen := make(map[string]bool, len(inventory))
	for _, c := range inventory {
		if seen[c.ID] {
			return ErrRouting
		}
		seen[c.ID] = true
		if r.agent[c.PolicyID] && c.Kind != "restore" {
			continue
		}
		index, ok := r.policies[c.PolicyID]
		if !ok || !r.kinds[c.Kind] {
			if c.State == "running" || c.State == "reconciling" || c.Reconciling {
				return ErrRouting
			}
			continue
		}
		batches[index] = append(batches[index], c)
	}
	slow := false
	for i := range r.children {
		if err := ctx.Err(); err != nil {
			return err
		}
		switch result := r.recoverChild(ctx, i, batches[i], r.share(ctx, len(r.children)-i)); result {
		case 0:
		case planFenced:
			closed[i] = planFenced
		case planSlow:
			closed[i], slow = planSlow, true
		default:
			return ErrRouting
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	r.closed, r.batches = closed, batches
	r.mu.Unlock()
	if len(closed) == len(r.children) && !slow {
		return ErrRouting
	}
	r.phase.Store(2)
	return nil
}

// share divides the time that is left between the children not yet checked.
// The part kept back lets the last one end before the time of all is over.
func (r *Router) share(ctx context.Context, left int) time.Duration {
	end, ok := ctx.Deadline()
	if !ok || len(r.retry) == 0 {
		return 0
	}
	remaining := time.Until(end)
	return (remaining - remaining/recoverShare) / time.Duration(left)
}

// recoverChild runs one complete check. Only the end of its own time makes it
// slow. Damage found in that very moment counts as slow as well: nothing opens
// without a complete check, and the next one finds it again.
func (r *Router) recoverChild(ctx context.Context, i int, batch []state.Claim, limit time.Duration) planState {
	own, cancel := ctx, context.CancelFunc(func() {})
	if limit > 0 {
		own, cancel = context.WithTimeout(ctx, limit)
	}
	defer cancel()
	// The state must not end the check on its own: that would look like damage.
	err := r.children[i].Recover(state.Patient(own), batch)
	switch {
	case err == nil:
		return 0
	case err == ErrPlanFenced:
		return planFenced
	case limit > 0 && ctx.Err() == nil && own.Err() == context.DeadlineExceeded:
		return planSlow
	}
	r.mu.Lock()
	r.refused, r.refusedBy = err, i
	r.mu.Unlock()
	return planDamaged
}

// Refused returns the plan and the finding that keep this router closed, for
// the log of the server only.
func (r *Router) Refused() (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, id := range r.scope.PolicyIDs {
		if r.refused != nil && r.policies[id] == r.refusedBy {
			return id, r.refused
		}
	}
	return "", nil
}

// RecoverSlow checks the slow children again, each with up to limit, and opens
// those that pass. It returns when none is slow any more or the pauses are used
// up. Any finding other than the end of the time halts the router for good.
func (r *Router) RecoverSlow(ctx context.Context, limit time.Duration) error {
	if r.phase.Load() != 2 || !r.retrying.CompareAndSwap(false, true) || limit <= 0 {
		return ErrRouting
	}
	for n, pause := range r.retry {
		slow := r.slowChildren()
		if len(slow) == 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(pause):
		}
		for _, i := range slow {
			result := r.recoverChild(ctx, i, r.batches[i], limit)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			r.mu.Lock()
			switch {
			case result == 0:
				delete(r.closed, i)
			case result == planSlow && n == len(r.retry)-1:
				r.closed[i] = planTooSlow
			case result == planSlow || result == planFenced:
				r.closed[i] = result
			default:
				r.halted = true
			}
			halted := r.halted
			r.mu.Unlock()
			if halted {
				return ErrRouting
			}
		}
	}
	return nil
}

func (r *Router) slowChildren() []int {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []int
	for i := range r.children {
		if r.closed[i] == planSlow {
			out = append(out, i)
		}
	}
	return out
}

func (r *Router) child(ctx context.Context, c state.Claim) (Adapter, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if r.phase.Load() != 2 {
		return nil, ErrRouting
	}
	i, ok := r.policies[c.PolicyID]
	r.mu.Lock()
	closed := r.closed[i] != 0
	r.mu.Unlock()
	if !ok || !r.kinds[c.Kind] || closed {
		return nil, ErrRouting
	}
	return r.children[i], nil
}
func (r *Router) Inspect(ctx context.Context, c state.Claim) (state.Outcome, error) {
	child, err := r.child(ctx, c)
	if err != nil {
		return state.Outcome{JobID: c.ID, ExecutionID: c.ExecutionID, Status: state.Unknown}, err
	}
	return child.Inspect(ctx, c)
}
func (r *Router) Execute(ctx context.Context, c state.Claim) error {
	child, err := r.child(ctx, c)
	if err != nil {
		return err
	}
	return child.Execute(ctx, c)
}
