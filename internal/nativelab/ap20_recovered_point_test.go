//go:build linux && amd64

package nativelab

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"ur-backupos/internal/jobs"
	"ur-backupos/internal/secrets"
	"ur-backupos/internal/state"
)

func TestNativeRecoveredStateKeepsPointButNotOldExecutionRights(t *testing.T) {
	f := newAdapterFixture(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), 75*time.Second)
	defer cancel()
	b := f.config.Bindings[0]
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	want, err := manifest(b.SourcePath)
	must(err)
	must(f.store.Enqueue(ctx, state.Job{ID: "complete-point", PolicyID: b.PolicyID}))
	runner := jobs.Runner{Store: f.store, Adapter: f.adapter, Workers: 1, OperationTimeout: time.Minute, LeaseDuration: 3 * time.Second}
	active, stop := context.WithCancel(ctx)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- runner.Run(active); close(done) }()
	t.Cleanup(func() {
		stop()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("fixture runner did not stop")
		}
	})
	awaitNativeJob(t, f.store, "complete-point", "succeeded")
	stop()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal("runner join failed", err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	must(f.adapter.Close())
	before, err := f.store.Inventory(ctx)
	must(err)
	if len(before) != 1 || before[0].State != "succeeded" || len(before[0].Reference) != 64 {
		t.Fatal("first job did not commit an exact point")
	}
	must(f.store.Enqueue(ctx, state.Job{ID: "pending-execution", PolicyID: b.PolicyID}))
	prior, err := f.store.ClaimNext(ctx, time.Now().UTC(), 1, time.Minute)
	must(err)
	if prior.ID != "pending-execution" || prior.State != "running" || prior.ExecutionID == "" {
		t.Fatal("fresh control claim missing")
	}
	external, foreign := filepath.Join(f.lab.root, "external"), filepath.Join(f.lab.root, "foreign")
	must(secrets.InitializeIdentity(external))
	must(secrets.InitializeIdentity(foreign))
	bundle, stage := filepath.Join(f.lab.root, "external-archive"), filepath.Join(f.lab.root, "export-stage")
	must(f.store.ExportVaultRecovery(ctx, state.LocalVaultCaller(), f.config.VaultIdentity, filepath.Join(external, "recipient.txt"), stage, bundle))
	if _, err := f.store.InspectClaim(ctx, prior, time.Now().UTC()); err != nil {
		t.Fatal("live lease was not active during online backup", err)
	}
	controller := f.store.Directory()
	must(f.store.Close())
	for _, p := range []string{controller, filepath.Dir(f.config.VaultIdentity), b.SourcePath, stage} {
		must(os.Rename(p, p+"-offline"))
		if _, err := os.Lstat(p); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("original fixture path still available")
		}
	}
	restored, key := filepath.Join(f.lab.root, "replacement-state"), filepath.Join(f.lab.root, "replacement-vault")
	if err := state.RestoreVaultRecovery(ctx, bundle, filepath.Join(foreign, "identity.txt"), restored, key); err == nil {
		t.Fatal("foreign recovery key accepted")
	}
	for _, p := range []string{restored, key} {
		if _, err := os.Lstat(p); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("wrong recovery key created output")
		}
	}
	must(state.RestoreVaultRecovery(ctx, bundle, filepath.Join(external, "identity.txt"), restored, key))
	reopened, err := state.Open(ctx, restored)
	must(err)
	defer reopened.Close()
	pending, err := reopened.VaultRecoveryPending(ctx)
	must(err)
	if !pending {
		t.Fatal("expected recovered controller fence")
	}
	recovered, err := reopened.Inventory(ctx)
	must(err)
	if len(recovered) != 2 || recovered[0].ID != before[0].ID || recovered[0].Reference != before[0].Reference || recovered[0].ExecutionID != before[0].ExecutionID || recovered[0].State != "succeeded" ||
		recovered[1].ID != prior.ID || recovered[1].ExecutionID != prior.ExecutionID || !recovered[1].Reconciling || recovered[1].Reference != "" {
		t.Fatal("recovery substituted point or accepted unverified execution")
	}
	if _, err := reopened.InspectClaim(ctx, prior, time.Now().UTC()); err == nil {
		t.Fatal("old claim restored privilege")
	}
	if _, err := reopened.ClaimNext(ctx, time.Now().UTC(), 1, time.Minute); err == nil || errors.Is(err, state.ErrNoJob) {
		t.Fatal("recovered controller did not block a new claim")
	}
	called := false
	consume := func(io.Reader) error { called = true; return nil }
	identity := filepath.Join(key, "identity.txt")
	if err := reopened.UseJobSecret(ctx, prior, b.Password, identity, consume); err == nil || called {
		t.Fatal("old claim accessed recovered secret")
	}
	if err := reopened.UseOwnerSecret(ctx, b.Password, identity, consume); err == nil || called {
		t.Fatal("owner secret released from fenced vault")
	}
	// A separately held synthetic repository key is used only by the
	// independent read/restore probe, never obtained from the pending vault.
	var snapshots []struct {
		ID string `json:"id"`
	}
	must(json.Unmarshal(f.lab.run(t, 0, "snapshots"), &snapshots))
	if len(snapshots) != 1 || snapshots[0].ID != recovered[0].Reference {
		t.Fatal("restored state does not match the native repository point")
	}
	target := filepath.Join(f.lab.root, "recovered-backend-point")
	f.lab.run(t, 0, "restore", recovered[0].Reference+":"+b.SourcePath, "--target", target, "--verify", "--overwrite", "never")
	got, err := manifest(target)
	must(err)
	if !reflect.DeepEqual(want, got) {
		t.Fatal("recovered native restore did not match contents and metadata")
	}
	t.Logf("online vault export, wrong-key refusal, preserved commitment, fenced old lease and new claims, independent native restore (%d entries)", len(got))
}
