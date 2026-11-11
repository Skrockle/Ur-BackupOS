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
	if e := store.CreateRetentionPin(ctx, state.LocalVaultCaller(), pin); e != nil {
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
	inventory, e := store.Inventory(ctx)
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
}
