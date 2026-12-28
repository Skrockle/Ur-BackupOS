package jobs

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"ur-backupos/internal/state"
)

// slowProbe needs longer than its time in the first checks.
type slowProbe struct {
	routedProbe
	slow   int32 // checks that run out of time
	checks atomic.Int32
	then   error
}

func (p *slowProbe) Recover(ctx context.Context, _ []state.Claim) error {
	if p.checks.Add(1) <= p.slow {
		<-ctx.Done()
		return errors.New("engine canceled")
	}
	return p.then
}

func slowPlan(policy string, slow int32, then error) *slowProbe {
	return &slowProbe{routedProbe: *probe(policy), slow: slow, then: then}
}

func slowRouter(t *testing.T, limit time.Duration, pauses []time.Duration, children ...Adapter) *Router {
	t.Helper()
	r, err := NewRouter(children...)
	if err != nil {
		t.Fatal(err)
	}
	r.RetrySlow(pauses...)
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	if err = r.Recover(ctx, nil); err != nil {
		t.Fatal("one slow plan stopped all:", err)
	}
	return r
}

// patientProbe records how long the state may take during each check.
type patientProbe struct {
	*slowProbe
	times []time.Duration
}

func (p *patientProbe) Recover(ctx context.Context, batch []state.Claim) error {
	p.times = append(p.times, state.TransactionTime(ctx))
	return p.slowProbe.Recover(ctx, batch)
}

// A busy state must not look like damage: only the time of the plan counts.
func TestStartupCheckGivesTheStateItsWholeTime(t *testing.T) {
	p := &patientProbe{slowProbe: slowPlan("busy", 1, nil)}
	r, err := NewRouter(probe("fast"), p)
	if err != nil {
		t.Fatal(err)
	}
	r.RetrySlow(time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if err := r.Recover(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if err := r.RecoverSlow(context.Background(), time.Minute); err != nil {
		t.Fatal(err)
	}
	if len(p.times) != 2 || p.times[0] > 200*time.Millisecond || p.times[1] < 50*time.Second {
		t.Fatal("state access has its own limit", p.times)
	}
}

func offers(r *Router, policy string) bool {
	for _, id := range r.ClaimScope().PolicyIDs {
		if id == policy {
			return true
		}
	}
	return false
}

func TestSlowPlanStaysClosedUntilItsCheckPasses(t *testing.T) {
	fast, slow := probe("fast"), slowPlan("slow", 2, nil)
	r := slowRouter(t, 200*time.Millisecond, []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond}, slow, fast)
	if !offers(r, "fast") || r.Held("fast") {
		t.Fatal("the slow plan held the fast one")
	}
	if _, err := r.Inspect(context.Background(), routedClaim("j", "slow", "running")); offers(r, "slow") || !r.Held("slow") || err == nil {
		t.Fatal("unchecked plan is open")
	}
	if s := r.Slow(); len(s) != 1 || s[0] != (PlanCheck{"slow", false}) {
		t.Fatal(s)
	}
	if err := r.RecoverSlow(context.Background(), 20*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if !offers(r, "slow") || r.Held("slow") || len(r.Slow()) != 0 || slow.checks.Load() != 3 {
		t.Fatal("plan did not open after a complete check", slow.checks.Load())
	}
	if r.RecoverSlow(context.Background(), time.Second) == nil {
		t.Fatal("second owner of the checks accepted")
	}
}

func TestSlowPlanStopsAfterTheLastCheck(t *testing.T) {
	fast, slow := probe("fast"), slowPlan("slow", 100, nil)
	r := slowRouter(t, 100*time.Millisecond, []time.Duration{time.Millisecond, time.Millisecond}, fast, slow)
	if err := r.RecoverSlow(context.Background(), 5*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if s := r.Slow(); slow.checks.Load() != 3 || len(s) != 1 || !s[0].Final || !r.Held("slow") || offers(r, "slow") || !offers(r, "fast") {
		t.Fatal("no clear end", slow.checks.Load(), s)
	}
}

func TestOnlyTheEndOfTheTimeIsRepeated(t *testing.T) {
	damage := errors.New("damaged")
	pauses := []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond}
	t.Run("damage at the start closes all", func(t *testing.T) {
		bad := slowPlan("bad", 0, damage)
		r, _ := NewRouter(probe("fast"), bad)
		r.RetrySlow(pauses...)
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if r.Recover(ctx, nil) == nil || r.RecoverSlow(context.Background(), time.Second) == nil || bad.checks.Load() != 1 {
			t.Fatal("damage was repeated or confined")
		}
		if plan, err := r.Refused(); plan != "bad" || err != damage {
			t.Fatal("the log does not name the plan", plan, err)
		}
	})
	t.Run("damage in a later check closes all", func(t *testing.T) {
		bad := slowPlan("bad", 1, damage)
		r := slowRouter(t, 100*time.Millisecond, pauses, probe("fast"), bad)
		if r.RecoverSlow(context.Background(), time.Second) == nil || !r.Halted() || !r.Held("fast") || len(r.ClaimScope().PolicyIDs) != 0 || bad.checks.Load() != 2 {
			t.Fatal("damage was repeated or confined")
		}
		if plan, err := r.Refused(); plan != "bad" || err != damage {
			t.Fatal("the log does not name the plan", plan, err)
		}
	})
	t.Run("execution without a result closes its plan", func(t *testing.T) {
		ended := slowPlan("ended", 1, ErrPlanFenced)
		r := slowRouter(t, 100*time.Millisecond, pauses, probe("fast"), ended)
		if err := r.RecoverSlow(context.Background(), time.Second); err != nil || offers(r, "ended") || !offers(r, "fast") || ended.checks.Load() != 2 {
			t.Fatal("plan not kept closed", err)
		}
	})
	t.Run("without the option the old rule holds", func(t *testing.T) {
		r, _ := NewRouter(probe("fast"), slowPlan("slow", 1, nil))
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		defer cancel()
		if r.Recover(ctx, nil) == nil {
			t.Fatal("slow plan accepted")
		}
	})
	t.Run("the end of the server is no slow plan", func(t *testing.T) {
		r, _ := NewRouter(probe("fast"), slowPlan("slow", 1, nil))
		r.RetrySlow(pauses...)
		ctx, cancel := context.WithCancel(context.Background())
		time.AfterFunc(10*time.Millisecond, cancel)
		if r.Recover(ctx, nil) == nil {
			t.Fatal("canceled check accepted")
		}
	})
}

// recordingPlan answers executions, so that the runner can finish jobs.
type recordingPlan struct {
	slowProbe
	mu      sync.Mutex
	done    map[string]bool
	started chan string
	hold    chan struct{}
}

func recording(policy string, slow int32, then error) *recordingPlan {
	return &recordingPlan{slowProbe: *slowPlan(policy, slow, then), done: map[string]bool{}, started: make(chan string, 8)}
}
func (p *recordingPlan) Inspect(_ context.Context, c state.Claim) (state.Outcome, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := state.Outcome{JobID: c.ID, ExecutionID: c.ExecutionID, Status: state.Absent, Quiescent: true}
	if p.done[c.ID] {
		out.Status, out.Reference = state.Committed, "ref-"+c.ID
	}
	return out, nil
}
func (p *recordingPlan) Execute(ctx context.Context, c state.Claim) error {
	p.started <- c.ID
	if p.hold != nil {
		select {
		case <-p.hold:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	p.mu.Lock()
	p.done[c.ID] = true
	p.mu.Unlock()
	return nil
}

func twoPlanStore(t *testing.T) *state.Store {
	t.Helper()
	s, _ := store(t)
	ctx := context.Background()
	for _, id := range []string{"fast", "slow"} {
		for _, err := range []error{
			s.CreateSource(ctx, state.Source{ID: "source-" + id, Kind: "linux"}),
			s.CreateTarget(ctx, state.Target{ID: "target-" + id, Kind: "local"}),
			s.CreatePolicy(ctx, state.Policy{ID: id, SourceID: "source-" + id, TargetID: "target-" + id}),
			s.Enqueue(ctx, state.Job{ID: id + "-job", PolicyID: id}),
		} {
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	return s
}

func jobState(t *testing.T, s *state.Store, id string) string {
	t.Helper()
	c, ok, err := s.JobRecord(context.Background(), id)
	if err != nil || !ok {
		t.Fatal(id, ok, err)
	}
	return c.State
}

func TestRunnerWorksWhileASlowPlanIsCheckedAgain(t *testing.T) {
	s := twoPlanStore(t)
	fast, slow := recording("fast", 0, nil), recording("slow", 1, nil)
	router, err := NewRouter(slow, fast)
	if err != nil {
		t.Fatal(err)
	}
	router.RetrySlow(1500 * time.Millisecond)
	runner := &Runner{Store: s, Adapter: router, Workers: 1, OperationTimeout: 5 * time.Second, RecoveryTimeout: 300 * time.Millisecond}
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan error, 1)
	go func() { ended <- runner.Run(ctx) }()
	defer func() { cancel(); <-ended }()
	expect := func(p *recordingPlan, id string) {
		t.Helper()
		select {
		case got := <-p.started:
			if got != id {
				t.Fatal(got)
			}
		case <-time.After(20 * time.Second):
			t.Fatal("job did not start: " + id)
		}
	}
	expect(fast, "fast-job")
	if !router.Held("slow") || slow.checks.Load() != 1 {
		t.Fatal("the fast plan waited for the slow one")
	}
	expect(slow, "slow-job")
	if slow.checks.Load() != 2 {
		t.Fatal("job without a complete check")
	}
}

func TestDamageInALaterCheckLetsTheRunningJobEnd(t *testing.T) {
	s := twoPlanStore(t)
	fast, bad := recording("fast", 0, nil), recording("slow", 1, errors.New("damaged"))
	fast.hold = make(chan struct{})
	router, err := NewRouter(bad, fast)
	if err != nil {
		t.Fatal(err)
	}
	router.RetrySlow(time.Second)
	runner := &Runner{Store: s, Adapter: router, Workers: 2, OperationTimeout: 30 * time.Second, RecoveryTimeout: 300 * time.Millisecond}
	ended := make(chan error, 1)
	go func() { ended <- runner.Run(context.Background()) }()
	<-fast.started
	for end := time.Now().Add(20 * time.Second); !router.Halted(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("damage not found")
		}
	}
	select {
	case err := <-ended:
		t.Fatal("running job was cut off:", err)
	case <-time.After(300 * time.Millisecond):
	}
	close(fast.hold)
	if err := <-ended; err == nil {
		t.Fatal("damage was no error")
	}
	if got := jobState(t, s, "fast-job"); got != "succeeded" {
		t.Fatal("result lost", got)
	}
	if got := jobState(t, s, "slow-job"); got != "queued" {
		t.Fatal("job of the damaged plan ran", got)
	}
}
