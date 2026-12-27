package jobs

import (
	"context"
	"errors"
	"reflect"
	"sort"
	"sync/atomic"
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
	phase    atomic.Uint32   // 0: new, 1: recovery started/failed, 2: all recovered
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

func (r *Router) ClaimScope() state.ClaimScope {
	return r.scope.Clone()
}

// Recover can run once. A partial failure cannot be retried on the same router;
// already recovered children must not be mistaken for a globally safe inventory.
func (r *Router) Recover(ctx context.Context, inventory []state.Claim) error {
	if !r.phase.CompareAndSwap(0, 1) || len(inventory) > 4096 {
		return ErrRouting
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	batches := make([][]state.Claim, len(r.children))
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
	for i, child := range r.children {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := child.Recover(ctx, batches[i]); err != nil {
			return ErrRouting
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	r.phase.Store(2)
	return nil
}

func (r *Router) child(ctx context.Context, c state.Claim) (Adapter, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if r.phase.Load() != 2 {
		return nil, ErrRouting
	}
	i, ok := r.policies[c.PolicyID]
	if !ok || !r.kinds[c.Kind] {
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
