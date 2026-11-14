package restic

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/state"
	"ur-backupos/internal/testsupport"
)

func TestDeferredNativeRequestSurvivesRestartWithoutConsumingAttempt(t *testing.T) {
	if !privatefs.Supported() {
		t.Skip("native private files unavailable")
	}
	ctx := context.Background()
	base := testsupport.TempDir(t)
	store, e := state.Initialize(ctx, filepath.Join(base, "state"))
	if e != nil {
		t.Fatal(e)
	}
	defer store.Close()
	for _, e := range []error{store.CreateSource(ctx, state.Source{ID: "source", Kind: "linux"}), store.CreateTarget(ctx, state.Target{ID: "target", Kind: "local"}), store.CreatePolicy(ctx, state.Policy{ID: "daily", SourceID: "source", TargetID: "target"}), store.Enqueue(ctx, state.Job{ID: "job", PolicyID: "daily"})} {
		if e != nil {
			t.Fatal(e)
		}
	}
	repo := filepath.Join(base, "repository")
	if e = os.Mkdir(repo, 0o700); e != nil {
		t.Fatal(e)
	}
	for _, name := range []string{"snapshots", "locks"} {
		if e = os.Mkdir(filepath.Join(repo, name), 0o700); e != nil {
			t.Fatal(e)
		}
	}
	data := []byte("synthetic encrypted config for metadata-only test")
	if e = os.WriteFile(filepath.Join(repo, "config"), data, 0o600); e != nil {
		t.Fatal(e)
	}
	sum := sha256.Sum256(data)
	binding := Binding{PolicyID: "daily", SourceID: "source", RepositoryID: "target", NativeRepositoryID: strings.Repeat("a", 64), NativeConfigSHA256: hex.EncodeToString(sum[:]), RepositoryPath: repo}
	info, e := store.AuditStatus(ctx)
	if e != nil {
		t.Fatal(e)
	}
	cfg := Config{Store: store, RuntimeDirectory: filepath.Join(base, "runtime")}
	manifest := runtimeManifest{Format: 1, Instance: info.Instance, Bindings: []Binding{binding}}
	root, guard, e := openRuntime(cfg, manifest, true)
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	defer guard.Close()
	claim, e := store.ClaimNext(ctx, time.Now(), 1, time.Minute)
	if e != nil {
		t.Fatal(e)
	}
	req, e := prepareOperation(cfg.RuntimeDirectory, binding, info.Instance, claim)
	if e != nil {
		t.Fatal(e)
	}
	result := resultRecord{Format: 1, RequestDigest: objectDigest(req), Status: "deferred", Exit: -1, Started: false}
	if e = writeResult(cfg.RuntimeDirectory, req, result); e != nil {
		t.Fatal(e)
	}
	if e = store.DeferUnstarted(ctx, claim, time.Now(), state.Outcome{JobID: claim.ID, ExecutionID: claim.ExecutionID, Status: state.Absent, Quiescent: true, NotStarted: true}); e != nil {
		t.Fatal(e)
	}
	inventory, e := store.Inventory(ctx)
	if e != nil || inventory[0].Attempt != 0 {
		t.Fatal("unused attempt consumed", e)
	}
	// A minimal metadata-only adapter: Recover intentionally executes no engine
	// and releases no password. Engine/platform behavior is covered natively.
	adapter := &Adapter{config: cfg, manifest: manifest, ctx: ctx, bindings: map[string]Binding{"daily": binding}, active: map[string]bool{}}
	if e = adapter.Recover(ctx, inventory); e != nil {
		t.Fatal("safe deferred request blocked restart", e)
	}
}
func TestResultRequiresIndependentFullCompletionReceipt(t *testing.T) {
	req := requestRecord{Format: 1, Instance: strings.Repeat("a", 32), JobID: "job", PolicyID: "daily", ExecutionID: strings.Repeat("b", 32), Attempt: 1, BindingDigest: strings.Repeat("c", 64)}
	good := resultRecord{Format: 1, RequestDigest: objectDigest(req), Status: "committed", Exit: 0, Started: true, SnapshotID: strings.Repeat("d", 64), SnapshotDigest: strings.Repeat("e", 64)}
	if !validResult(req, good) {
		t.Fatal("complete receipt rejected")
	}
	for _, change := range []func(*resultRecord){func(r *resultRecord) { r.Exit = 3 }, func(r *resultRecord) { r.Started = false }, func(r *resultRecord) { r.SnapshotDigest = "" }, func(r *resultRecord) { r.RequestDigest = strings.Repeat("f", 64) }, func(r *resultRecord) { r.Status = "unknown" }} {
		bad := good
		change(&bad)
		if validResult(req, bad) {
			t.Fatal("unconfirmed completion accepted")
		}
	}
}

func TestAuthorityEpochChangeCannotReuseOldRuntimeBinding(t *testing.T) {
	if !privatefs.Supported() {
		t.Skip("private native files unavailable")
	}
	dir := filepath.Join(testsupport.TempDir(t), "runtime")
	cfg := Config{RuntimeDirectory: dir}
	manifest := runtimeManifest{Format: 1, AuthorityEpoch: 1, Instance: strings.Repeat("a", 32)}
	root, guard, e := openRuntime(cfg, manifest, true)
	if e != nil {
		t.Fatal(e)
	}
	guard.Close()
	root.Close()
	manifest.AuthorityEpoch = 2
	if root, guard, e := openRuntime(cfg, manifest, false); e == nil {
		guard.Close()
		root.Close()
		t.Fatal("old authority runtime reused after recovery epoch change")
	}
}

func TestNativeTemporaryLockArtifactIsNotQuiescentInventory(t *testing.T) {
	if !privatefs.Supported() {
		t.Skip("private filesystem unsupported")
	}
	repo := filepath.Join(testsupport.TempDir(t), "repo")
	if os.Mkdir(repo, 0700) != nil || os.Mkdir(filepath.Join(repo, "locks"), 0700) != nil {
		t.Fatal("mkdir")
	}
	binding := Binding{RepositoryPath: repo}
	if !nativeLocksAbsent(binding) {
		t.Fatal("fixture")
	}
	if err := os.WriteFile(filepath.Join(repo, "locks", strings.Repeat("a", 64)+"-tmp-1234"), []byte("synthetic interrupted native lock publication"), 0600); err != nil {
		t.Fatal(err)
	}
	if nativeLocksAbsent(binding) {
		t.Fatal("temporary native lock artifact bypassed inventory fence")
	}
}

// Network repositories carry no local lock directory: the native locks are
// repository objects managed by the engine itself, so the local lock check
// never applies to a network binding.
func TestNetworkRepositoryNativeLocksAbsent(t *testing.T) {
	if !nativeLocksAbsent(Binding{RepositoryKind: "rest", RepositoryURL: "rest:https://127.0.0.1:18432/"}) {
		t.Fatal("rest binding rejected by the local lock check")
	}
	if !nativeLocksAbsent(Binding{RepositoryKind: "s3", Endpoint: "https://127.0.0.1:9110", Bucket: "lab-source-backups"}) {
		t.Fatal("s3 binding rejected by the local lock check")
	}
	if nativeLocksAbsent(Binding{RepositoryPath: "/nonexistent-ubos-repository"}) {
		t.Fatal("local binding without a repository accepted")
	}
}
