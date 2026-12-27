package restic

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/state"
)

// refusedRestore leaves a final refusal of the policy in the state, without
// any journal.
func refusedRestore(t *testing.T, store *state.Store, id, policy, digest string) state.Claim {
	t.Helper()
	ctx, now := context.Background(), time.Now().UTC()
	if err := store.Enqueue(ctx, state.Job{ID: id, PolicyID: policy, Kind: "restore"}); err != nil {
		t.Fatal(err)
	}
	c, err := store.ClaimNext(ctx, now, 1, time.Minute)
	if err != nil || c.ID != id {
		t.Fatal(c.ID, err)
	}
	if err := store.Resolve(ctx, c, now, state.Outcome{JobID: c.ID, ExecutionID: c.ExecutionID, Status: state.RejectedBeforeStart, Quiescent: true, NotStarted: true, RejectionDigest: digest}); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestRebuiltRuntimeCoversOnlyRefusalsFromBefore(t *testing.T) {
	cfg, _, _ := destinationFixture(t)
	if err := os.Mkdir(cfg.RuntimeDirectory, 0o700); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, policy := range []string{"lost", "other"} {
		for _, err := range []error{cfg.Store.CreateSource(ctx, state.Source{ID: "source-" + policy, Kind: "linux"}), cfg.Store.CreateTarget(ctx, state.Target{ID: "repo-" + policy, Kind: "local"}), cfg.Store.CreatePolicy(ctx, state.Policy{ID: policy, SourceID: "source-" + policy, TargetID: "repo-" + policy})} {
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	refusedRestore(t, cfg.Store, "before", "lost", strings.Repeat("a", 64))
	refusedRestore(t, cfg.Store, "foreign", "other", strings.Repeat("b", 64))
	owned := map[string]Binding{"lost": {PolicyID: "lost"}}
	recoverWith := func(bindings map[string]Binding) error {
		_, err := (&Adapter{config: cfg, bindings: bindings}).recoverRestoreRejections(ctx, map[string]state.Claim{}, nil)
		return err
	}
	if recoverWith(owned) == nil {
		t.Fatal("refusal without journal accepted before the runtime was recorded as created anew")
	}
	cfg.Bindings = []Binding{{PolicyID: "lost"}}
	if err := writeRebuilt(ctx, cfg, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := recoverWith(owned); err != nil {
		t.Fatal("listed refusal still blocks", err)
	}
	if recoverWith(map[string]Binding{"other": {PolicyID: "other"}}) == nil {
		t.Fatal("refusal of another plan covered")
	}
	if writeRebuilt(ctx, cfg, time.Now()) == nil {
		t.Fatal("record replaced")
	}
	refusedRestore(t, cfg.Store, "after", "lost", strings.Repeat("c", 64))
	if recoverWith(owned) == nil {
		t.Fatal("later refusal without journal accepted")
	}
}

func TestDamagedRebuiltRecordBlocks(t *testing.T) {
	cfg, _, _ := destinationFixture(t)
	if err := os.Mkdir(cfg.RuntimeDirectory, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeRebuilt(context.Background(), cfg, time.Now()); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(cfg.RuntimeDirectory, "rebuilt", rebuiltFile)
	if err := os.WriteFile(file, []byte(`{"format":1,"recorded":1,"rej`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := (&Adapter{config: cfg}).recoverRestoreRejections(context.Background(), nil, nil); err == nil {
		t.Fatal("damaged record accepted")
	}
}
