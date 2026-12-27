package jobs

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
	"ur-backupos/internal/state"
)

type routedProbe struct {
	scope                   state.ClaimScope
	inventory               []state.Claim
	recoverFn               func(context.Context) error
	inspections, executions int
}

func (p *routedProbe) ClaimScope() state.ClaimScope { return p.scope }
func (p *routedProbe) Recover(ctx context.Context, inventory []state.Claim) error {
	p.inventory = append([]state.Claim{}, inventory...)
	if p.recoverFn != nil {
		return p.recoverFn(ctx)
	}
	return nil
}
func (p *routedProbe) Inspect(_ context.Context, c state.Claim) (state.Outcome, error) {
	p.inspections++
	return state.Outcome{JobID: c.ID, ExecutionID: c.ExecutionID, Status: state.Absent, Quiescent: true}, nil
}
func (p *routedProbe) Execute(context.Context, state.Claim) error { p.executions++; return nil }
func probe(policy string) *routedProbe {
	return &routedProbe{scope: state.ClaimScope{PolicyIDs: []string{policy}, Kinds: []string{"backup"}}}
}
func routedClaim(id, policy, status string) state.Claim {
	return state.Claim{Job: state.Job{ID: id, PolicyID: policy, Kind: "backup", State: status}}
}

func TestRouterBarrierAndExactRouting(t *testing.T) {
	a, b := probe("a"), probe("b")
	r, err := NewRouter(a, b)
	if err != nil {
		t.Fatal(err)
	}
	c := routedClaim("job", "b", "running")
	if _, err = r.Inspect(context.Background(), c); err == nil {
		t.Fatal("inspect before recovery")
	}
	if err = r.Execute(context.Background(), c); err == nil {
		t.Fatal("execute before recovery")
	}
	history := []state.Claim{routedClaim("old", "a", "failed"), c, routedClaim("future", "unavailable", "queued")}
	if err = r.Recover(context.Background(), history); err != nil {
		t.Fatal(err)
	}
	if len(a.inventory) != 1 || a.inventory[0].ID != "old" || len(b.inventory) != 1 || b.inventory[0].ID != "job" {
		t.Fatal("lost or crossed history")
	}
	if _, err = r.Inspect(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	if err = r.Execute(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	if a.executions != 0 || a.inspections != 0 || b.executions != 1 || b.inspections != 1 {
		t.Fatal("wrong adapter")
	}
	c.Kind = "prune"
	if err = r.Execute(context.Background(), c); err == nil {
		t.Fatal("unsupported kind")
	}
	if err = r.Recover(context.Background(), history); err == nil {
		t.Fatal("repeated recovery")
	}
}
func TestRouterScopeIsImmutable(t *testing.T) {
	a, b := probe("a"), probe("b")
	r, err := NewRouter(a, b)
	if err != nil {
		t.Fatal(err)
	}
	a.scope.PolicyIDs[0] = "other"
	scope := r.ClaimScope()
	scope.PolicyIDs[0] = "changed"
	scope.Kinds[0] = "prune"
	if !reflect.DeepEqual(r.ClaimScope(), state.ClaimScope{PolicyIDs: []string{"a", "b"}, Kinds: []string{"backup"}}) {
		t.Fatal("mutable scope")
	}
	if err = r.Recover(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if err = r.Execute(context.Background(), routedClaim("j", "a", "running")); err != nil {
		t.Fatal(err)
	}
}
func TestRouterRejectsAmbiguousCapabilities(t *testing.T) {
	for _, tc := range []struct {
		name     string
		children []Adapter
	}{
		{"empty", nil}, {"nil", []Adapter{nil}}, {"overlap", []Adapter{probe("a"), probe("a")}},
		{"cross product", []Adapter{probe("a"), &routedProbe{scope: state.ClaimScope{PolicyIDs: []string{"b"}, Kinds: []string{"restore"}}}}},
		{"empty scope", []Adapter{&routedProbe{}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := NewRouter(tc.children...); err == nil {
				t.Fatal("accepted")
			}
		})
	}
}
func TestRouterUnknownActiveBlocksBeforeChildren(t *testing.T) {
	for _, status := range []string{"running", "reconciling"} {
		t.Run(status, func(t *testing.T) {
			a := probe("a")
			r, _ := NewRouter(a)
			if err := r.Recover(context.Background(), []state.Claim{routedClaim("foreign", "b", status)}); err == nil {
				t.Fatal("foreign active accepted")
			}
			if a.inventory != nil {
				t.Fatal("child invoked before global validation")
			}
			if err := r.Execute(context.Background(), routedClaim("j", "a", "running")); err == nil {
				t.Fatal("barrier opened")
			}
		})
	}
}
func TestRouterPartialFailureAndCancellationKeepBarrier(t *testing.T) {
	for _, cancelled := range []bool{false, true} {
		a, b := probe("a"), probe("b")
		r, _ := NewRouter(a, b)
		ctx, cancel := context.WithCancel(context.Background())
		b.recoverFn = func(context.Context) error {
			if err := r.Execute(context.Background(), routedClaim("j", "a", "running")); err == nil {
				t.Fatal("early adapter released during recovery")
			}
			if cancelled {
				cancel()
				return nil
			}
			return errors.New("unknown native operation")
		}
		if err := r.Recover(ctx, nil); err == nil {
			t.Fatal("failed recovery accepted")
		}
		cancel()
		if err := r.Execute(context.Background(), routedClaim("j", "a", "running")); err == nil {
			t.Fatal("partial recovery released")
		}
	}
}

func TestRouterConcurrentRecoveryBarrier(t *testing.T) {
	a := probe("a")
	entered, release := make(chan struct{}), make(chan struct{})
	a.recoverFn = func(context.Context) error { close(entered); <-release; return nil }
	r, _ := NewRouter(a)
	done := make(chan error, 1)
	go func() { done <- r.Recover(context.Background(), nil) }()
	<-entered
	if err := r.Execute(context.Background(), routedClaim("j", "a", "running")); err == nil {
		t.Error("execution during recovery")
	}
	if err := r.Recover(context.Background(), nil); err == nil {
		t.Error("concurrent recovery")
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := r.Execute(context.Background(), routedClaim("j", "a", "running")); err != nil {
		t.Fatal(err)
	}
}

func TestRouterRejectsTypedNilAndLimits(t *testing.T) {
	var nilProbe *routedProbe
	if _, err := NewRouter(nilProbe); err == nil {
		t.Fatal("typed nil")
	}
	children := make([]Adapter, 9)
	for i := range children {
		children[i] = probe(fmt.Sprintf("p%d", i))
	}
	if _, err := NewRouter(children...); err == nil {
		t.Fatal("too many children")
	}
	a, b := probe("a"), probe("b")
	a.scope.PolicyIDs = nil
	for i := 0; i < 32; i++ {
		a.scope.PolicyIDs = append(a.scope.PolicyIDs, fmt.Sprintf("p%d", i))
	}
	if _, err := NewRouter(a, b); err == nil {
		t.Fatal("too many union policies")
	}
	r, _ := NewRouter(probe("a"))
	inv := make([]state.Claim, 4097)
	if err := r.Recover(context.Background(), inv); err == nil {
		t.Fatal("unbounded inventory")
	}
	r, _ = NewRouter(probe("a"))
	c := routedClaim("duplicate", "a", "failed")
	if err := r.Recover(context.Background(), []state.Claim{c, c}); err == nil {
		t.Fatal("duplicate history")
	}
}

func TestRunnerRouterRecoveryFailureNeverClaims(t *testing.T) {
	s, _ := store(t)
	a, b := probe("policy"), probe("second")
	b.recoverFn = func(context.Context) error { return errors.New("native inventory conflict") }
	router, err := NewRouter(a, b)
	if err != nil {
		t.Fatal(err)
	}
	runner := Runner{Store: s, Adapter: router, Workers: 2, OperationTimeout: time.Second}
	if err = runner.Run(context.Background()); err == nil {
		t.Fatal("runner started after partial inventory")
	}
	inventory, err := s.Inventory(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(inventory) != 1 || inventory[0].Attempt != 0 || inventory[0].State != "queued" || a.executions != 0 || b.executions != 0 {
		t.Fatal("claim or execution escaped global barrier")
	}
}

func TestRouterCancellationAndOutcomeRemainUntrustedOnFailure(t *testing.T) {
	a := probe("a")
	r, _ := NewRouter(a)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := r.Recover(ctx, nil); !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled recovery", err)
	}
	if a.inventory != nil {
		t.Fatal("cancelled recovery reached child")
	}
	c := routedClaim("j", "a", "running")
	c.ExecutionID = "execution"
	outcome, err := r.Inspect(context.Background(), c)
	if err == nil || outcome.Status != state.Unknown || outcome.Quiescent || outcome.JobID != c.ID || outcome.ExecutionID != c.ExecutionID {
		t.Fatal("failure manufactured completion")
	}
	r, _ = NewRouter(probe("a"))
	if err = r.Recover(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if err = r.Execute(ctx, c); !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled execution", err)
	}
}

func TestRouterCatalogCapabilitiesAreExactAndImmutable(t *testing.T) {
	a, b := probe("a"), probe("b")
	for _, child := range []*routedProbe{a, b} {
		child.scope.Kinds = []string{state.CatalogJob}
		child.scope.Catalogs = []state.CatalogClaimCapability{{PolicyID: child.scope.PolicyIDs[0], DestinationID: "target", DestinationDigest: strings.Repeat("a", 64)}}
	}
	r, err := NewRouter(b, a)
	if err != nil {
		t.Fatal(err)
	}
	expected := r.ClaimScope()
	if len(expected.Catalogs) != 2 || expected.Catalogs[0].PolicyID != "a" || expected.Catalogs[1].PolicyID != "b" {
		t.Fatal("catalog union crossed policy")
	}
	a.scope.Catalogs[0].DestinationDigest = strings.Repeat("b", 64)
	exposed := r.ClaimScope()
	exposed.Catalogs[0].DestinationID = "foreign"
	if !reflect.DeepEqual(expected, r.ClaimScope()) {
		t.Fatal("catalog scope aliases caller")
	}
	if err := r.Recover(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	c := routedClaim("catalog", "a", "running")
	c.Kind = state.CatalogJob
	if err := r.Execute(context.Background(), c); err != nil || a.executions != 1 || b.executions != 0 {
		t.Fatal("catalog routing changed", err)
	}
}

// A running backup of a restore-only policy belongs to the agent dispatch
// owner. Two restore runtimes behind one router must start next to it.
func TestRouterLeavesAgentBackupsToTheirOwner(t *testing.T) {
	restoreOnly := func(policy string) *routedProbe {
		return &routedProbe{scope: state.ClaimScope{PolicyIDs: []string{policy}, RestoreOnly: []string{policy}, Kinds: []string{"restore"}, Restores: []state.RestoreClaimCapability{{PolicyID: policy, DestinationID: "restore-" + policy, DestinationDigest: strings.Repeat("a", 64), Selection: state.RestoreWholeRoot}}}}
	}
	restore := routedClaim("restore", "a", "reconciling")
	restore.Kind = "restore"
	build := func() (*Router, *routedProbe) {
		t.Helper()
		a, b := restoreOnly("a"), restoreOnly("b")
		r, err := NewRouter(a, b)
		if err != nil {
			t.Fatal(err)
		}
		return r, a
	}
	r, a := build()
	if err := r.Recover(context.Background(), []state.Claim{routedClaim("backup", "b", "reconciling"), restore}); err != nil {
		t.Fatal("agent backup blocked the restore owner:", err)
	}
	if len(a.inventory) != 1 || a.inventory[0].ID != "restore" {
		t.Fatal("restore not routed to its owner")
	}
	if got := r.ClaimScope().RestoreOnly; !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Fatal("restore-only policies lost:", got)
	}
	// A blocked plan has no adapter here. Its agent backup is no conflict
	// either, but an unfinished restore of it still blocks everything.
	r, _ = build()
	if err := r.Recover(context.Background(), []state.Claim{routedClaim("backup", "blocked", "running")}); err == nil {
		t.Fatal("unknown running policy accepted")
	}
	r, _ = build()
	r.AgentPolicies("blocked")
	if err := r.Recover(context.Background(), []state.Claim{routedClaim("backup", "blocked", "running")}); err != nil {
		t.Fatal(err)
	}
	r, _ = build()
	r.AgentPolicies("blocked")
	lost := routedClaim("lost", "blocked", "reconciling")
	lost.Kind = "restore"
	if err := r.Recover(context.Background(), []state.Claim{lost}); err == nil {
		t.Fatal("unfinished restore without its owner accepted")
	}
}

// An execution without a result closes its own plan; the other plan runs.
func TestRunnerRouterFencesOnlyTheReportedPlan(t *testing.T) {
	s, _ := store(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	for _, err := range []error{
		s.CreateSource(ctx, state.Source{ID: "source-second", Kind: "linux"}),
		s.CreateTarget(ctx, state.Target{ID: "target-second", Kind: "local"}),
		s.CreatePolicy(ctx, state.Policy{ID: "second", SourceID: "source-second", TargetID: "target-second"}),
		s.Enqueue(ctx, state.Job{ID: "job-second", PolicyID: "second"}),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	a, b := probe("policy"), probe("second")
	a.recoverFn = func(context.Context) error { return ErrPlanFenced }
	router, err := NewRouter(a, b)
	if err != nil {
		t.Fatal(err)
	}
	executed := make(chan struct{})
	runCtx, stop := context.WithCancel(ctx)
	defer stop()
	runner := Runner{Store: s, Adapter: &watchedRouter{router, executed}, Workers: 1, OperationTimeout: time.Second}
	done := make(chan error, 1)
	go func() { done <- runner.Run(runCtx) }()
	select {
	case <-executed:
	case err := <-done:
		t.Fatal("other plan blocked", err)
	}
	stop()
	<-done
	if a.inspections != 0 || a.executions != 0 {
		t.Fatal("fenced plan was used")
	}
	inventory, err := s.Inventory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range inventory {
		if c.PolicyID == "policy" && (c.Attempt != 0 || c.State != "queued") {
			t.Fatal("fenced plan claimed", c.State)
		}
	}
	if _, err := router.Inspect(ctx, routedClaim("j", "policy", "running")); err == nil {
		t.Fatal("fenced plan inspected")
	}
}

type watchedRouter struct {
	*Router
	executed chan struct{}
}

func (w *watchedRouter) Execute(ctx context.Context, c state.Claim) error {
	err := w.Router.Execute(ctx, c)
	select {
	case <-w.executed:
	default:
		close(w.executed)
	}
	return err
}

func TestRouterWithEveryPlanFencedStaysClosed(t *testing.T) {
	a := probe("a")
	a.recoverFn = func(context.Context) error { return ErrPlanFenced }
	r, _ := NewRouter(a)
	if r.Recover(context.Background(), nil) == nil {
		t.Fatal("router without a usable plan opened")
	}
	// A second child with a real conflict still closes everything.
	a, b, c := probe("a"), probe("b"), probe("c")
	a.recoverFn = func(context.Context) error { return ErrPlanFenced }
	c.recoverFn = func(context.Context) error { return errors.New("unknown native operation") }
	r, _ = NewRouter(a, b, c)
	if r.Recover(context.Background(), nil) == nil || r.Execute(context.Background(), routedClaim("j", "b", "running")) == nil {
		t.Fatal("conflict confined to one plan")
	}
}
