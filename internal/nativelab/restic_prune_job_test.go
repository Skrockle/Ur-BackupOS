//go:build linux && amd64

package nativelab

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	native "ur-backupos/internal/restic"
	"ur-backupos/internal/state"
)

// The runner claims the admitted prune job and executes the native forget
// with the request's retention parameters: the pinned snapshot survives, the
// aged one is forgotten, the newest stays by the keep-last quota. Without the
// profile the job stays queued without consuming attempts.
func TestNativePruneJobExecution(t *testing.T) {
	f := newAdapterFixture(t, true)
	store, lab := f.store, f.lab
	ctx := context.Background()
	// Re-initialize with the prune profile. The runtime config bundle is
	// immutable, so the profiled adapter uses a fresh runtime directory; the
	// backups below write their receipts there.
	if e := f.adapter.Close(); e != nil {
		t.Fatal(e)
	}
	cfg := f.config
	cfg.PruneJobs = true
	cfg.RuntimeDirectory = filepath.Join(f.lab.root, "prune-journal")
	adapter, e := native.Initialize(ctx, cfg)
	if e != nil {
		t.Fatal("prune profile initialization", e)
	}
	defer adapter.Close()
	f.adapter = adapter
	f.config = cfg
	_, ref1 := f.backup(t, "prune-job-first", true)
	ref2 := f.backupExtra(t, "prune-job-second")
	ref3 := f.backupExtra(t, "prune-job-third")
	sum := sha256.Sum256([]byte("prune-job-pin"))
	pin := state.RetentionPin{ID: hex.EncodeToString(sum[:])[:32], RepositoryID: "lab-repo", SnapshotID: ref1, Reason: "lab pin"}
	if e := f.store.CreateRetentionPin(ctx, state.LocalVaultCaller(), pin); e != nil {
		t.Fatal(e)
	}
	// The prune job is admitted after the backups: the backup helper claims
	// with an unscoped ClaimNext, so a queued prune job would win the race.
	// The execution uses the real clock, so the minimum protection window and
	// a real wait age the snapshots beyond the window.
	if e := store.CreatePruneRequest(ctx, state.LocalVaultCaller(), "prune-job-native", "lab-daily", time.Minute, 1); e != nil {
		t.Fatal(e)
	}
	time.Sleep(65 * time.Second)
	// The runner's startup reconciles a fresh adapter: the backup helper's
	// Recover is a one-shot admission, so reopen before the runner. The
	// unchanged config matches the immutable runtime bundle.
	if e := adapter.Close(); e != nil {
		t.Fatal(e)
	}
	adapter, e = native.Open(ctx, cfg)
	if e != nil {
		t.Fatal("runner reopen", e)
	}
	defer adapter.Close()
	f.adapter = adapter
	stop := runQualifiedNativeRunner(t, store, adapter)
	awaitNativeJob(t, store, "prune-job-native", "succeeded")
	stop()
	// The pinned snapshot survives, the aged one is forgotten, the newest stays.
	left := snapshotIDs(t, lab)
	if len(left) != 2 {
		t.Fatalf("pin and keep-last must survive the job execution: %v", left)
	}
	found1, found3 := false, false
	for _, id := range left {
		if id == ref1 {
			found1 = true
		}
		if id == ref3 {
			found3 = true
		}
	}
	if !found1 || !found3 {
		t.Fatalf("kept snapshots missing after the job execution: %v", left)
	}
	// The execution journal binds the forgotten set to the job identity.
	inventory, e := f.store.Inventory(ctx)
	if e != nil {
		t.Fatal(e)
	}
	execution := ""
	for _, c := range inventory {
		if c.ID == "prune-job-native" {
			execution = c.ExecutionID
		}
	}
	if execution == "" {
		t.Fatal("prune execution identity unavailable")
	}
	raw, e := os.ReadFile(filepath.Join(cfg.RuntimeDirectory, "prune-operations", execution, "result", "result.json"))
	if e != nil {
		t.Fatal("prune result journal unavailable", e)
	}
	var result struct {
		Status    string   `json:"status"`
		Forgotten []string `json:"forgotten"`
	}
	if json.Unmarshal(raw, &result) != nil || result.Status != "committed" {
		t.Fatalf("prune result journal wrong: %s", raw)
	}
	if len(result.Forgotten) != 1 || result.Forgotten[0] != ref2 {
		t.Fatalf("journal forgotten set wrong: %v", result.Forgotten)
	}
	// The data block garbage collection: the repack journal is committed and
	// the repository integrity was verified by the execution's check.
	raw, e = os.ReadFile(filepath.Join(cfg.RuntimeDirectory, "prune-operations", execution, "repack", "repack.json"))
	if e != nil {
		t.Fatal("repack journal unavailable", e)
	}
	var repack struct {
		Status string `json:"status"`
	}
	if json.Unmarshal(raw, &repack) != nil || repack.Status != "committed" {
		t.Fatalf("repack journal wrong: %s", raw)
	}
}

// The free space gate defers the data block garbage collection on a
// critically full filesystem: the job still succeeds (the metadata removal is
// confirmed), the journal records the deferred GC, and nothing is deleted
// beyond the policy-driven forget.
func TestNativePruneJobDefersGarbageCollection(t *testing.T) {
	f := newAdapterFixture(t, true)
	if e := f.adapter.Close(); e != nil {
		t.Fatal(e)
	}
	cfg := f.config
	cfg.PruneJobs = true
	cfg.RuntimeDirectory = filepath.Join(f.lab.root, "prune-defer-journal")
	ctx := context.Background()
	adapter, e := native.Initialize(ctx, cfg)
	if e != nil {
		t.Fatal(e)
	}
	defer adapter.Close()
	f.adapter = adapter
	f.config = cfg
	// The keep-last quote holds the newest snapshot; the aged first one is
	// forgotten. No pin here: with a pin on the second snapshot the keep-last
	// quote would hold the first one and nothing would be forgotten.
	_, ref1 := f.backup(t, "defer-gc-first", true)
	f.backupExtra(t, "defer-gc-second")
	if e := f.store.CreatePruneRequest(ctx, state.LocalVaultCaller(), "defer-gc-native", "lab-daily", time.Minute, 1); e != nil {
		t.Fatal(e)
	}
	time.Sleep(65 * time.Second)
	previous := native.MinPruneFreeSpace
	native.MinPruneFreeSpace = ^uint64(0)
	// The runner's startup reconciles a fresh adapter: the backup helper's
	// Recover is a one-shot admission, so reopen before the runner.
	if e := adapter.Close(); e != nil {
		t.Fatal(e)
	}
	adapter, e = native.Open(ctx, cfg)
	if e != nil {
		t.Fatal("runner reopen", e)
	}
	defer adapter.Close()
	f.adapter = adapter
	stop := runQualifiedNativeRunner(t, f.store, adapter)
	awaitNativeJob(t, f.store, "defer-gc-native", "succeeded")
	stop()
	native.MinPruneFreeSpace = previous
	// The forget honored the pin; the GC was deferred, not silently dropped.
	inventory, e := f.store.Inventory(ctx)
	if e != nil {
		t.Fatal(e)
	}
	execution := ""
	for _, c := range inventory {
		if c.ID == "defer-gc-native" {
			execution = c.ExecutionID
		}
	}
	raw, e := os.ReadFile(filepath.Join(cfg.RuntimeDirectory, "prune-operations", execution, "result", "result.json"))
	if e != nil {
		t.Fatal("prune result journal unavailable", e)
	}
	var result struct {
		Forgotten []string `json:"forgotten"`
	}
	if json.Unmarshal(raw, &result) != nil || len(result.Forgotten) != 1 || result.Forgotten[0] != ref1 {
		t.Fatalf("journal forgotten set wrong: %v", result.Forgotten)
	}
	raw, e = os.ReadFile(filepath.Join(cfg.RuntimeDirectory, "prune-operations", execution, "repack", "repack.json"))
	if e != nil {
		t.Fatal("repack journal unavailable", e)
	}
	var repack struct {
		Status string `json:"status"`
	}
	if json.Unmarshal(raw, &repack) != nil || repack.Status != "deferred" {
		t.Fatalf("repack journal wrong: %s", raw)
	}
}
