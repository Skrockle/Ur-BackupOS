//go:build linux && amd64

package nativelab

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/load"

	native "ur-backupos/internal/restic"
	"ur-backupos/internal/state"
)

func pruneProfileFixture(t *testing.T) adapterFixture {
	t.Helper()
	f := newAdapterFixture(t, true)
	if e := f.adapter.Close(); e != nil {
		t.Fatal(e)
	}
	cfg := f.config
	cfg.PruneJobs = true
	cfg.RuntimeDirectory = filepath.Join(f.lab.root, "prune-guard-journal")
	ctx := context.Background()
	adapter, e := native.Initialize(ctx, cfg)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { adapter.Close() })
	f.adapter = adapter
	f.config = cfg
	return f
}

// The Abnahme guards: an expired management lease never deletes, the resource
// locks serialize concurrent backup and prune jobs, and the runner restart
// recovers from the execution journal without re-execution.
func TestNativePruneJobAbnahmeGuards(t *testing.T) {
	ctx := context.Background()

	// An expired management lease never deletes: the fresh claim check blocks
	// the execution before any native work.
	t.Run("stale-lease", func(t *testing.T) {
		f := pruneProfileFixture(t)
		_, ref1 := f.backup(t, "guard-first", true)
		_ = ref1
		if e := f.store.CreatePruneRequest(ctx, state.LocalVaultCaller(), "guard-prune-1", "lab-daily", time.Minute, 1); e != nil {
			t.Fatal(e)
		}
		claim, e := f.store.ClaimNext(ctx, time.Now().UTC(), 1, time.Second)
		if e != nil {
			t.Fatal(e)
		}
		time.Sleep(2 * time.Second)
		if e = f.adapter.Execute(ctx, claim); e == nil {
			t.Fatal("expired management lease executed the prune")
		}
		inventory, e := f.store.Inventory(ctx)
		if e != nil {
			t.Fatal(e)
		}
		for _, c := range inventory {
			if c.ID == "guard-prune-1" && c.State == "succeeded" {
				t.Fatal("expired lease produced a successful prune")
			}
		}
	})

	// The resource locks serialize concurrent backup and prune jobs: while the
	// backup claim holds the source and target locks, the prune job is not
	// claimable at all, and it becomes claimable after the backup resolves.
	t.Run("concurrency", func(t *testing.T) {
		f := pruneProfileFixture(t)
		_, ref1 := f.backup(t, "guard-first", true)
		_ = ref1
		if e := f.store.CreatePruneRequest(ctx, state.LocalVaultCaller(), "guard-prune-2", "lab-daily", time.Minute, 1); e != nil {
			t.Fatal(e)
		}
		if e := f.store.Enqueue(ctx, state.Job{ID: "guard-second", PolicyID: "lab-daily"}); e != nil {
			t.Fatal(e)
		}
		scope := f.adapter.ClaimScope()
		backupScope := state.ClaimScope{PolicyIDs: scope.PolicyIDs, Kinds: []string{"backup"}}
		backupClaim, e := f.store.ClaimNextObservedScoped(ctx, time.Now().UTC(), 2, time.Minute, load.Sample{}, backupScope)
		if e != nil || backupClaim.Kind != "backup" {
			t.Fatal("backup not claimable", e)
		}
		// The prune job stays queued while the backup holds the locks: with two
		// workers the refusal comes from the resource locks, not the limit.
		if _, e = f.store.ClaimNextObservedScoped(ctx, time.Now().UTC(), 2, time.Minute, load.Sample{}, scope); !errors.Is(e, state.ErrNoJob) {
			t.Fatalf("prune job claimed while the backup holds the locks: %v", e)
		}
		before, e := f.adapter.Inspect(ctx, backupClaim)
		if e != nil || before.Status != state.Absent {
			t.Fatal("backup inspection", e)
		}
		if e = f.adapter.Execute(ctx, backupClaim); e != nil {
			t.Fatal("backup execute", e)
		}
		after, e := f.adapter.Inspect(ctx, backupClaim)
		if e != nil || after.Status != state.Committed {
			t.Fatal("backup result", e)
		}
		if e = f.store.Resolve(ctx, backupClaim, time.Now().UTC(), after); e != nil {
			t.Fatal(e)
		}
		pruneClaim, e := f.store.ClaimNextObservedScoped(ctx, time.Now().UTC(), 2, time.Minute, load.Sample{}, scope)
		if e != nil || pruneClaim.Kind != "prune" {
			t.Fatal("prune job not claimable after the backup resolved", e)
		}
		if pruneClaim.Kind != "prune" {
			t.Fatalf("wrong job claimed: %+v", pruneClaim)
		}
	})

	// A process loss between the directory creation and the launch record is
	// published as unstarted and retried, never fenced: the claim is drained,
	// the empty directory replaced, and the observation stays unstarted.
	t.Run("process-loss", func(t *testing.T) {
		f := pruneProfileFixture(t)
		_, ref1 := f.backup(t, "guard-first", true)
		_ = ref1
		if e := f.store.CreatePruneRequest(ctx, state.LocalVaultCaller(), "guard-prune-4", "lab-daily", time.Minute, 1); e != nil {
			t.Fatal(e)
		}
		claim, e := f.store.ClaimNext(ctx, time.Now().UTC(), 1, time.Minute)
		if e != nil {
			t.Fatal(e)
		}
		window := filepath.Join(f.config.RuntimeDirectory, "prune-operations", claim.ExecutionID)
		os.RemoveAll(window)
		if err := os.Mkdir(window, 0o700); err != nil {
			t.Fatal(err)
		}
		observation, e := f.adapter.Inspect(ctx, claim)
		if e != nil || observation.Status != state.Absent || !observation.NotStarted || !observation.Quiescent {
			t.Fatalf("process loss not published as unstarted: %+v %v", observation, e)
		}
	})

	// A tampered result journal never yields a false success: the atomically
	// committed reference binds the original result digest, so any content
	// change fences the owner instead of reporting success (SEC-012).
	t.Run("result-tamper", func(t *testing.T) {
		f := pruneProfileFixture(t)
		_, ref1 := f.backup(t, "guard-first", true)
		_ = ref1
		if e := f.store.CreatePruneRequest(ctx, state.LocalVaultCaller(), "guard-prune-5", "lab-daily", time.Minute, 1); e != nil {
			t.Fatal(e)
		}
		// The runner's startup reconciles a fresh adapter: the backup helper's
		// Recover is a one-shot admission, so reopen before the runner.
		if e := f.adapter.Close(); e != nil {
			t.Fatal(e)
		}
		runnerAdapter, e := native.Open(ctx, f.config)
		if e != nil {
			t.Fatal(e)
		}
		f.adapter = runnerAdapter
		stop := runQualifiedNativeRunner(t, f.store, runnerAdapter)
		awaitNativeJob(t, f.store, "guard-prune-5", "succeeded")
		stop()
		if e := runnerAdapter.Close(); e != nil {
			t.Fatal(e)
		}
		f.adapter = runnerAdapter
		inventory, e := f.store.Inventory(ctx)
		if e != nil {
			t.Fatal(e)
		}
		execution := ""
		for _, c := range inventory {
			if c.ID == "guard-prune-5" {
				execution = c.ExecutionID
			}
		}
		resultFile := filepath.Join(f.config.RuntimeDirectory, "prune-operations", execution, "result", "result.json")
		raw, e := os.ReadFile(resultFile)
		if e != nil {
			t.Fatal(e)
		}
		tampered := strings.Replace(string(raw), `"committed"`, `"aged-out"`, 1)
		if tampered == string(raw) {
			t.Fatal("tamper payload did not apply")
		}
		if err := os.WriteFile(resultFile, []byte(tampered), 0o600); err != nil {
			t.Fatal(err)
		}
		reopened, e := native.Open(ctx, f.config)
		if e != nil {
			t.Fatal(e)
		}
		defer reopened.Close()
		claim := state.Claim{ID: "guard-prune-5", Kind: "prune", ExecutionID: execution}
		if _, e = reopened.Inspect(ctx, claim); e == nil {
			t.Fatal("tampered result journal did not fence the owner")
		}
	})

	// The runner restart recovers from the execution journal without
	// re-execution: the resolved job stays resolved with its reference.
	t.Run("restart", func(t *testing.T) {
		f := pruneProfileFixture(t)
		_, ref1 := f.backup(t, "guard-first", true)
		_ = ref1
		if e := f.store.CreatePruneRequest(ctx, state.LocalVaultCaller(), "guard-prune-3", "lab-daily", time.Minute, 1); e != nil {
			t.Fatal(e)
		}
		// The runner's startup reconciles a fresh adapter: the backup helper's
		// Recover is a one-shot admission, so reopen before the runner.
		if e := f.adapter.Close(); e != nil {
			t.Fatal(e)
		}
		reopenedForRunner, e := native.Open(ctx, f.config)
		if e != nil {
			t.Fatal(e)
		}
		f.adapter = reopenedForRunner
		stop := runQualifiedNativeRunner(t, f.store, reopenedForRunner)
		awaitNativeJob(t, f.store, "guard-prune-3", "succeeded")
		stop()
		inventory, e := f.store.Inventory(ctx)
		if e != nil {
			t.Fatal(e)
		}
		reference := ""
		for _, c := range inventory {
			if c.ID == "guard-prune-3" {
				reference = c.Reference
			}
		}
		if reference == "" {
			t.Fatal("prune job not resolved")
		}
		if e := f.adapter.Close(); e != nil {
			t.Fatal(e)
		}
		reopened, e := native.Open(ctx, f.config)
		if e != nil {
			t.Fatal(e)
		}
		defer reopened.Close()
		if e = reopened.Recover(ctx, inventory); e != nil {
			t.Fatal("restart recovery", e)
		}
		after, e := f.store.Inventory(ctx)
		if e != nil {
			t.Fatal(e)
		}
		for _, c := range after {
			if c.ID == "guard-prune-3" && (c.Reference != reference || c.State != "succeeded") {
				t.Fatalf("restart changed the resolved prune job: %+v", c)
			}
		}
	})
}
