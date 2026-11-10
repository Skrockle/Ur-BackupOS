//go:build linux && amd64

package nativelab

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"
	"time"

	"ur-backupos/internal/archives"
	"ur-backupos/internal/state"
)

// backupExtra runs one additional backup on an already-recovered adapter:
// Recover is a one-shot admission, so follow-up backups claim directly.
func (f adapterFixture) backupExtra(t *testing.T, job string) string {
	t.Helper()
	ctx := context.Background()
	if e := f.store.Enqueue(ctx, state.Job{ID: job, PolicyID: "lab-daily"}); e != nil {
		t.Fatal(e)
	}
	c, e := f.store.ClaimNext(ctx, time.Now().UTC(), 1, time.Minute)
	if e != nil {
		t.Fatal(e)
	}
	before, e := f.adapter.Inspect(ctx, c)
	if e != nil || before.Status != state.Absent || !before.Quiescent {
		t.Fatal("initial inspection", e)
	}
	if e = f.adapter.Execute(ctx, c); e != nil {
		t.Fatal("native execute", e)
	}
	after, e := f.adapter.Inspect(ctx, c)
	if e != nil || after.Status != state.Committed || !after.Quiescent || len(after.Reference) != 64 {
		t.Fatal("no confirmed result", e)
	}
	if e = f.store.Resolve(ctx, c, time.Now().UTC(), after); e != nil {
		t.Fatal(e)
	}
	return after.Reference
}

// snapshotIDs returns the native snapshot listing of the lab repository.
func snapshotIDs(t *testing.T, lab nativeLab) []string {
	t.Helper()
	var snaps []struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(lab.run(t, 0, "snapshots"), &snaps) != nil {
		t.Fatal("native inventory unavailable")
	}
	out := make([]string, 0, len(snaps))
	for _, s := range snaps {
		out = append(out, s.ID)
	}
	return out
}

// The adapter prunes with fresh verdicts over the verified native inventory
// and the durable pins of the bound repository: the pinned snapshot survives,
// the aged one is forgotten, the newest stays by the keep-last quota. The
// forget removes snapshot metadata only; the data blocks stay until the
// separate repack stage. Nothing is forgotten without a deletion candidate.
func TestNativePruneForgetsAgedSnapshotsAndHonoursPins(t *testing.T) {
	f := newAdapterFixture(t, true)
	store, adapter, lab := f.store, f.adapter, f.lab
	ctx := context.Background()
	_, ref1 := f.backup(t, "prune-first", true)
	ref2 := f.backupExtra(t, "prune-second")
	ref3 := f.backupExtra(t, "prune-third")
	if len(snapshotIDs(t, lab)) != 3 {
		t.Fatal("three snapshots expected")
	}
	sum := sha256.Sum256([]byte("prune-pin"))
	pin := state.RetentionPin{ID: hex.EncodeToString(sum[:])[:32], RepositoryID: "lab-repo", SnapshotID: ref1, Reason: "lab pin"}
	if e := store.CreateRetentionPin(ctx, state.LocalVaultCaller(), pin); e != nil {
		t.Fatal(e)
	}
	if e := store.Enqueue(ctx, state.Job{ID: "prune-native", PolicyID: "lab-daily"}); e != nil {
		t.Fatal(e)
	}
	claim, e := store.ClaimNext(ctx, time.Now().UTC(), 1, time.Minute)
	if e != nil {
		t.Fatal(e)
	}
	outcome, e := adapter.Prune(ctx, claim, archives.RetentionPolicy{Window: 24 * time.Hour, KeepLast: 1}, time.Now().UTC().Add(48*time.Hour))
	if e != nil {
		t.Fatal("native prune", e)
	}
	if len(outcome.Pins) != 1 || outcome.Pins[0] != ref1 {
		t.Fatalf("durable pin not fed into the computation: %v", outcome.Pins)
	}
	if len(outcome.Verdicts) != 3 {
		t.Fatalf("verdicts wrong: %+v", outcome.Verdicts)
	}
	if len(outcome.Forgotten) != 1 {
		t.Fatalf("exactly the aged unpinned snapshot must be forgotten: %v", outcome.Forgotten)
	}
	if outcome.Forgotten[0] != ref2 {
		t.Fatalf("wrong snapshot forgotten: %v", outcome.Forgotten)
	}
	left := snapshotIDs(t, lab)
	if len(left) != 2 {
		t.Fatalf("pin and keep-last must survive the forget: %v", left)
	}
	for _, id := range []string{ref1, ref3} {
		found := false
		for _, got := range left {
			if got == id {
				found = true
			}
		}
		if !found {
			t.Fatalf("kept snapshot %s missing after the forget: %v", id, left)
		}
	}
	// Without a deletion candidate no forget is invoked at all.
	outcome, e = adapter.Prune(ctx, claim, archives.RetentionPolicy{Window: 24 * time.Hour, KeepLast: 1}, time.Now().UTC().Add(48*time.Hour))
	if e != nil {
		t.Fatal("prune without candidates", e)
	}
	if len(outcome.Forgotten) != 0 {
		t.Fatalf("nothing may be forgotten without a candidate: %v", outcome.Forgotten)
	}
	if len(snapshotIDs(t, lab)) != 2 {
		t.Fatal("candidate-free prune changed the native inventory")
	}
}
