package server

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/load"
	"ur-backupos/internal/state"
)

// abortedPlan is a server whose startup check fenced the plan of an aborted
// restore, like after a power failure.
func abortedPlan(t *testing.T, plans ...string) (o *agentPlanOwner, f *planFixture, job, execution string, paths planPaths) {
	t.Helper()
	f = newPlanFixture(t, plans...)
	for _, plan := range plans {
		f.create(t, plan)
	}
	last := plans[len(plans)-1]
	job, execution, paths = hungRestore(t, f, last)
	f.reopen(t)
	f.fenced[last] = true
	return f.owner(t), f, job, execution, paths
}

func TestConfirmedAbortOpensThePlanAfterARestart(t *testing.T) {
	for _, plans := range [][]string{{"b"}, {"a", "b"}} {
		t.Run(strings.Join(plans, "-"), func(t *testing.T) {
			o, f, job, execution, paths := abortedPlan(t, plans...)
			ctx := context.Background()
			if _, ok := o.abandonable(ctx, job); ok {
				t.Fatal("offered before the startup check")
			}
			done := startPlans(t, o)
			want := PlansActive
			if len(plans) == 1 {
				want = PlansStopped // the only computer
			}
			waitPhase(t, o, want)
			if c, ok := o.abandonable(ctx, job); !ok || c.ExecutionID != execution {
				t.Fatal("not offered")
			}
			if _, ok := o.abandonable(ctx, "point"); ok {
				t.Fatal("finished backup offered")
			}
			if o.abandon(ctx, job, strings.Repeat("0", 32), "chef") == nil || o.abandon(ctx, "point", execution, "chef") == nil {
				t.Fatal("another execution closed")
			}
			if err := o.abandon(ctx, job, execution, "chef"); err != nil {
				t.Fatal(err)
			}
			if err := o.abandon(ctx, job, execution, "chef"); err != nil {
				t.Fatal("second confirmation:", err)
			}
			closed, err := f.store.AbandonedRestores(ctx, "b")
			if err != nil || len(closed) != 1 || closed[0].ExecutionID != execution || closed[0].Reason != "web:chef" {
				t.Fatal(closed, err)
			}
			if o.status().Phase != PlansPending {
				t.Fatal(o.status())
			}
			select {
			case err := <-done:
				if err != ErrRestart {
					t.Fatal(err)
				}
			case <-time.After(20 * time.Second):
				t.Fatal("no restart")
			}
			if _, err := os.Lstat(filepath.Join(paths.runtime(), "restore-target-"+execution)); !os.IsNotExist(err) {
				t.Fatal("journal still in place")
			}
			if data, err := os.ReadFile(filepath.Join(paths.target(), "abandoned-"+execution, "file")); err != nil || string(data) != "kept" {
				t.Fatal("files not kept", err)
			}
		})
	}
}

func TestOnlyAFencedPlanLetsARestoreBeClosed(t *testing.T) {
	ctx := context.Background()
	t.Run("damage", func(t *testing.T) {
		o, _, job, execution, _ := abortedPlan(t, "a", "b")
		for _, child := range o.services.jobs.adapter.(*routedJobAdapter).children[:1] {
			child.(*modelPlanAdapter).fail = true
		}
		startPlans(t, o)
		waitPhase(t, o, PlansStopped)
		if _, ok := o.abandonable(ctx, job); ok || o.abandon(ctx, job, execution, "chef") == nil {
			t.Fatal("closed next to damaged records")
		}
	})
	t.Run("not fenced", func(t *testing.T) {
		o, _, job, execution, _ := abortedPlan(t, "a", "b")
		for _, child := range o.services.jobs.adapter.(*routedJobAdapter).children {
			child.(*modelPlanAdapter).fenced = false
		}
		// The inventory of the model accepts the job; nothing fenced its plan.
		startPlans(t, o)
		waitPhase(t, o, PlansActive)
		if _, ok := o.abandonable(ctx, job); ok || o.abandon(ctx, job, execution, "chef") == nil {
			t.Fatal("closed without a startup check that stopped the plan")
		}
	})
}

// A restore that somebody works on, or whose result is known, stays open even
// when its plan is fenced.
func TestRunningOrFinishedRestoreIsNotClosed(t *testing.T) {
	ctx := context.Background()
	for name, resolve := range map[string]bool{"held": false, "known result": true} {
		t.Run(name, func(t *testing.T) {
			o, f, job, execution, _ := abortedPlan(t, "a", "b")
			startPlans(t, o)
			waitPhase(t, o, PlansActive)
			c, err := f.store.ClaimNextObservedScoped(ctx, time.Now().UTC(), 1, time.Minute, load.Sample{}, state.ClaimScope{PolicyIDs: []string{"b"}, Kinds: []string{"restore"}})
			if err != nil || c.ExecutionID != execution {
				t.Fatal(c, err)
			}
			if resolve {
				if err := f.store.Resolve(ctx, c, time.Now().UTC(), state.Outcome{JobID: job, ExecutionID: execution, Status: state.Committed, Reference: strings.Repeat("d", 64)}); err != nil {
					t.Fatal(err)
				}
			}
			if _, ok := o.abandonable(ctx, job); ok || o.abandon(ctx, job, execution, "chef") == nil {
				t.Fatal("closed")
			}
			if closed, err := f.store.AbandonedRestores(ctx, "b"); err != nil || len(closed) != 0 {
				t.Fatal(closed, err)
			}
		})
	}
}

// The power fails between closing the job and setting its files aside: the
// next start completes the step for this plan and touches nothing else.
func TestStartCompletesAnInterruptedConfirmation(t *testing.T) {
	ctx := context.Background()
	for _, step := range []string{"closed", "journal moved", "no evidence", "unknown journal"} {
		t.Run(step, func(t *testing.T) {
			f := newPlanFixture(t, "a", "b")
			f.create(t, "a")
			f.create(t, "b")
			job, execution, paths := hungRestore(t, f, "b")
			f.reopen(t)
			live := filepath.Join(paths.runtime(), "restore-target-"+execution)
			aside := filepath.Join(paths.runtime(), "abandoned", execution)
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			if step == "unknown journal" {
				f.open(t)
				if _, err := os.Lstat(live); err != nil {
					t.Fatal("open restore was touched without a confirmation", err)
				}
				return
			}
			_, err := f.store.AbandonRestore(ctx, job, execution, "web:chef", time.Now().UTC())
			must(err)
			if step != "closed" {
				must(os.MkdirAll(aside, 0o700))
				must(os.Rename(live, filepath.Join(aside, "journal")))
			}
			if step == "no evidence" {
				must(os.Rename(filepath.Join(paths.target(), "restore-"+execution), filepath.Join(paths.target(), "abandoned-"+execution)))
			}
			s := f.open(t)
			if len(s.blocked) != 0 || len(planIDs(s)) != 2 {
				t.Fatal(s.blocked)
			}
			for _, p := range []string{filepath.Join(aside, "journal"), filepath.Join(aside, "abandon.json"), filepath.Join(paths.target(), "abandoned-"+execution, "file")} {
				if _, err := os.Lstat(p); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := os.Lstat(live); !os.IsNotExist(err) {
				t.Fatal("journal still in place")
			}
		})
	}
	t.Run("step refused", func(t *testing.T) {
		f := newPlanFixture(t, "a", "b")
		f.create(t, "a")
		f.create(t, "b")
		job, execution, paths := hungRestore(t, f, "b")
		f.reopen(t)
		if _, err := f.store.AbandonRestore(ctx, job, execution, "web:chef", time.Now().UTC()); err != nil {
			t.Fatal(err)
		}
		// Something else already lies where the journal belongs.
		if err := os.MkdirAll(filepath.Join(paths.runtime(), "abandoned", execution, "journal"), 0o700); err != nil {
			t.Fatal(err)
		}
		s := f.open(t)
		if len(s.blocked) != 1 || s.blocked[0] != (BlockedPlan{"b", PlanUnusable}) || len(planIDs(s)) != 1 {
			t.Fatal("not confined to its plan", s.blocked)
		}
	})
}
