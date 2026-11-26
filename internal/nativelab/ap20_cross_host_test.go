//go:build linux && amd64

package nativelab

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"ur-backupos/internal/jobs"
	"ur-backupos/internal/state"
)

type ap20CrossHostProof struct {
	SourcePath, Snapshot, Completed, PriorID, PriorExecution string
	Manifest                                                 map[string]fileProof
}

func ap20CrossHostPath(t *testing.T, name string) string {
	t.Helper()
	out := os.Getenv(name)
	if out == "" {
		t.Skip("explicit cross-host phase opt-in required")
	}
	if !filepath.IsAbs(out) || filepath.Clean(out) != out {
		t.Fatal("absolute canonical phase directory required")
	}
	if canonical, err := filepath.EvalSymlinks(out); err != nil || canonical != out {
		t.Fatal("phase directory symlinks rejected")
	}
	if st, err := os.Stat(out); err != nil || !st.IsDir() || st.Mode().Perm() != 0700 {
		t.Fatal("phase directory must be private")
	}
	return out
}

func TestNativeAP20CrossHostExport(t *testing.T) {
	handoff := ap20CrossHostPath(t, "URBACKUPOS_AP20_EXPORT")
	entries, err := os.ReadDir(handoff)
	if err != nil || len(entries) != 1 || entries[0].Name() != "recipient.txt" {
		t.Fatal("phase directory must contain only the replacement recipient")
	}
	f := newAdapterFixture(t, true)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 70*time.Second)
	defer cancel()
	binding := f.config.Bindings[0]
	proof := ap20CrossHostProof{SourcePath: binding.SourcePath, Completed: "native-completed", PriorID: "previous-controller"}
	proof.Manifest, err = manifest(proof.SourcePath)
	must(err)
	must(f.store.Enqueue(ctx, state.Job{ID: proof.Completed, PolicyID: binding.PolicyID}))
	runner := jobs.Runner{Store: f.store, Adapter: f.adapter, Workers: 1, OperationTimeout: time.Minute, LeaseDuration: 5 * time.Second}
	active, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- runner.Run(active); close(done) }()
	defer func() {
		stop()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("fixture runner not joined")
		}
	}()
	awaitNativeJob(t, f.store, proof.Completed, "succeeded")
	stop()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal("unexpected runner exit", err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	must(f.adapter.Close())
	inv, err := f.store.Inventory(ctx)
	must(err)
	if len(inv) != 1 || inv[0].ID != proof.Completed || inv[0].State != "succeeded" || len(inv[0].Reference) != 64 {
		t.Fatal("no durable native point")
	}
	proof.Snapshot = inv[0].Reference
	must(f.store.Enqueue(ctx, state.Job{ID: proof.PriorID, PolicyID: binding.PolicyID}))
	prior, err := f.store.ClaimNext(ctx, time.Now().UTC(), 1, time.Minute)
	must(err)
	if prior.ID != proof.PriorID || prior.ExecutionID == "" {
		t.Fatal("no active claim for replacement test")
	}
	proof.PriorExecution = prior.ExecutionID
	must(f.store.ExportVaultRecovery(ctx, state.LocalVaultCaller(), f.config.VaultIdentity, filepath.Join(handoff, "recipient.txt"), filepath.Join(f.lab.root, "online-stage"), filepath.Join(handoff, "bundle")))
	if _, err = f.store.InspectClaim(ctx, prior, time.Now().UTC()); err != nil {
		t.Fatal("export did not capture a live claim")
	}
	must(f.store.Close())
	// Finalize the isolated repository export after the runner has joined.
	must(os.Rename(f.lab.repo, filepath.Join(handoff, "repository")))
	raw, err := json.Marshal(proof)
	must(err)
	must(os.WriteFile(filepath.Join(handoff, "control.json"), raw, 0600))
	// Independently held lab-only repository input; transfer separately from bundle.
	must(os.WriteFile(filepath.Join(handoff, "repository-password"), f.lab.password, 0600))
	t.Logf("private export staged: one native point, one live claim, %d manifest entries", len(proof.Manifest))
}

func TestNativeAP20CrossHostRestore(t *testing.T) {
	handoff := ap20CrossHostPath(t, "URBACKUPOS_AP20_IMPORT")
	l := newLab(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 70*time.Second)
	defer cancel()
	data, err := os.ReadFile(filepath.Join(handoff, "control.json"))
	must(err)
	var proof ap20CrossHostProof
	must(json.Unmarshal(data, &proof))
	if !filepath.IsAbs(proof.SourcePath) || len(proof.Snapshot) != 64 || len(proof.Manifest) != 264 {
		t.Fatal("invalid cross-host control")
	}
	if _, err = os.Lstat(proof.SourcePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("original source is accessible on replacement")
	}
	outDir, keyDir := filepath.Join(l.root, "restored-state"), filepath.Join(l.root, "restored-vault")
	server := filepath.Join(handoff, "urbackupos-server")
	run := func(identity string) ([]byte, error) {
		return exec.CommandContext(ctx, server, "vault-restore", "--bundle", filepath.Join(handoff, "bundle"), "--identity", filepath.Join(handoff, identity, "identity.txt"), "--state-out", outDir, "--key-out", keyDir).Output()
	}
	if _, err = run("foreign"); err == nil {
		t.Fatal("foreign replacement identity accepted")
	}
	for _, path := range []string{outDir, keyDir} {
		if _, err = os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("foreign identity produced output")
		}
	}
	raw, err := run("recipient")
	must(err)
	var result struct {
		Restored bool `json:"restored"`
		Pending  bool `json:"recovery_pending"`
	}
	must(json.Unmarshal(raw, &result))
	if !result.Restored || !result.Pending {
		t.Fatal("unfenced restore result")
	}
	before, err := os.ReadFile(filepath.Join(outDir, "state.db"))
	must(err)
	summary, err := exec.CommandContext(ctx, server, "support-summary", "--dir", outDir).Output()
	must(err)
	var public map[string]json.RawMessage
	must(json.Unmarshal(summary, &public))
	integers := []string{"format", "state_schema", "vault_events_used", "identity_events_used", "audit_receipts_used"}
	booleans := []string{"quota_alarm", "publication_pending", "witness_required"}
	if len(public) != len(integers)+len(booleans) {
		t.Fatal("unexpected replacement support fields")
	}
	for _, k := range integers {
		var value *int
		if err := json.Unmarshal(public[k], &value); err != nil || value == nil || *value < 0 {
			t.Fatal("non-integer replacement support field")
		}
	}
	for _, k := range booleans {
		var value *bool
		if err := json.Unmarshal(public[k], &value); err != nil || value == nil {
			t.Fatal("non-boolean replacement support field")
		}
	}
	after, err := os.ReadFile(filepath.Join(outDir, "state.db"))
	must(err)
	if !bytes.Equal(before, after) {
		t.Fatal("support summary changed recovered SQLite state")
	}
	reopened, err := state.Open(ctx, outDir)
	must(err)
	defer reopened.Close()
	pending, err := reopened.VaultRecoveryPending(ctx)
	must(err)
	if !pending {
		t.Fatal("replacement lost recovery fence")
	}
	inv, err := reopened.Inventory(ctx)
	must(err)
	if len(inv) != 2 || inv[0].ID != proof.Completed || inv[0].State != "succeeded" || inv[0].Reference != proof.Snapshot || inv[1].ID != proof.PriorID || inv[1].ExecutionID != proof.PriorExecution || !inv[1].Reconciling || inv[1].Reference != "" {
		t.Fatal("restored point or old execution did not match")
	}
	if _, err = reopened.ClaimNext(ctx, time.Now().UTC(), 1, time.Minute); err == nil || errors.Is(err, state.ErrNoJob) {
		t.Fatal("replacement accepts claims")
	}
	called := false
	if err = reopened.UseOwnerSecret(ctx, state.VaultReference{ID: "repository-password", Version: 1}, filepath.Join(keyDir, "identity.txt"), func(io.Reader) error { called = true; return nil }); err == nil || called {
		t.Fatal("replacement released a pending vault secret")
	}
	l.repo = filepath.Join(handoff, "repository")
	l.password, err = os.ReadFile(filepath.Join(handoff, "repository-password"))
	must(err)
	defer clear(l.password)
	var snapshots []snapshot
	must(json.Unmarshal(l.run(t, 0, "snapshots"), &snapshots))
	if len(snapshots) != 1 || !nativeID(snapshots[0].ID) || !nativeID(snapshots[0].Tree) || snapshots[0].Hostname != "lab-source" || snapshots[0].ID != proof.Snapshot || !reflect.DeepEqual(snapshots[0].Paths, []string{proof.SourcePath}) {
		t.Fatal("independent repository does not match recovered state")
	}
	target := filepath.Join(l.root, "replacement-restored")
	l.run(t, 0, "restore", proof.Snapshot+":"+proof.SourcePath, "--target", target, "--verify", "--overwrite", "never")
	got, err := manifest(target)
	must(err)
	if !reflect.DeepEqual(got, proof.Manifest) {
		t.Fatal("replacement restore differs in content or metadata")
	}
	t.Logf("real replacement CLI, foreign identity denied, old execution fenced, read-only support allowlist, claims and vault release blocked, independent native restore of %d entries", len(got))
}
