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

// hungRestore leaves a restore of the plan without a result, with its journal
// and box, and closes the store like a stopped server.
func hungRestore(t *testing.T, f *planFixture, plan string) (job, execution string, paths planPaths) {
	t.Helper()
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	services := openAgentPlans(f.cfg, f.store, nil, f.opener())
	var binding = services.jobs.restoreDestinations[0]
	for _, d := range services.jobs.restoreDestinations {
		if d.PolicyID() == plan {
			binding = d
		}
	}
	claim := func(kind string) state.Claim {
		t.Helper()
		c, err := f.store.ClaimNextObservedScoped(ctx, time.Now().UTC(), 1, time.Minute, load.Sample{}, state.ClaimScope{PolicyIDs: []string{plan}, Kinds: []string{kind}})
		must(err)
		return c
	}
	must(f.store.Enqueue(ctx, state.Job{ID: "point", PolicyID: plan}))
	point := claim("backup")
	must(f.store.Resolve(ctx, point, time.Now().UTC(), state.Outcome{JobID: point.ID, ExecutionID: point.ExecutionID, Status: state.Committed, Reference: strings.Repeat("a", 64), Quiescent: true}))
	must(f.store.CreateRestoreSelection(ctx, state.LocalVaultCaller(), "hung", "point", []string{"."}, binding))
	c := claim("restore")
	must(f.store.Resolve(ctx, c, time.Now().UTC(), state.Outcome{JobID: c.ID, ExecutionID: c.ExecutionID, Status: state.Unknown}))
	paths = f.cfg.AgentPlans.plan(plan)
	must(os.Mkdir(filepath.Join(paths.runtime(), "restore-target-"+c.ExecutionID), 0o700))
	parent, err := binding.OpenParent()
	must(err)
	must(parent.Mkdir("restore-"+c.ExecutionID, 0o700))
	must(parent.WriteFile("restore-"+c.ExecutionID+"/file", []byte("kept"), 0o600))
	must(parent.Close())
	_ = services.dispatch.Close()
	_ = services.completion.Close()
	_ = services.jobs.Close()
	closeAgentRepositories(services.objects, services.gateway)
	must(f.store.Close())
	return c.ID, c.ExecutionID, paths
}

func TestAbandonRestoreOfAnAppliancePlan(t *testing.T) {
	f := newPlanFixture(t, "a", "b")
	f.create(t, "a")
	f.create(t, "b")
	job, execution, paths := hungRestore(t, f, "b")
	ctx := context.Background()
	if _, err := AbandonRestore(ctx, f.cfg, job, strings.Repeat("0", 32), "lab"); err == nil {
		t.Fatal("foreign execution closed")
	}
	if _, err := AbandonOrphanRestoreBox(ctx, f.cfg, execution, "lab"); err == nil {
		t.Fatal("known execution treated as an orphan")
	}
	result, err := AbandonRestore(ctx, f.cfg, job, execution, "lab")
	if err != nil || result.Server != "ready-to-start" || !result.Files.Journal || !result.Files.Box || result.Files.PolicyID != "b" {
		t.Fatal(result, err)
	}
	if _, err := os.Lstat(filepath.Join(paths.runtime(), "abandoned", execution, "journal")); err != nil {
		t.Fatal(err)
	}
	store, err := state.Open(ctx, f.cfg.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	services := openAgentPlans(f.cfg, store, nil, f.opener())
	parent, err := services.jobs.restoreDestinations[1].OpenParent()
	if err != nil {
		t.Fatal(err)
	}
	if data, err := parent.ReadFile("abandoned-" + execution + "/file"); err != nil || string(data) != "kept" {
		t.Fatal("box not kept", err)
	}
	// A box without any job, found in the plan it lies in.
	orphan := strings.Repeat("c", 32)
	if err := parent.Mkdir("restore-"+orphan, 0o700); err != nil {
		t.Fatal(err)
	}
	parent.Close()
	_ = services.dispatch.Close()
	_ = services.completion.Close()
	_ = services.jobs.Close()
	closeAgentRepositories(services.objects, services.gateway)
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if again, err := AbandonRestore(ctx, f.cfg, job, execution, "again"); err != nil || !again.State.Already {
		t.Fatal(again, err)
	}
	if aside, err := AbandonOrphanRestoreBox(ctx, f.cfg, orphan, "lab"); err != nil || !aside.Files.Box || aside.Files.PolicyID != "b" {
		t.Fatal(aside, err)
	}
	if _, err := AbandonOrphanRestoreBox(ctx, f.cfg, strings.Repeat("d", 32), "lab"); err == nil {
		t.Fatal("missing box reported as set aside")
	}
}
