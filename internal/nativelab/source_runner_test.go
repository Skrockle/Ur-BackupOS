//go:build linux && amd64

package nativelab

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
	"ur-backupos/internal/agentwire"
	"ur-backupos/internal/jobs"
	"ur-backupos/internal/privatefs"
	native "ur-backupos/internal/restic"
	"ur-backupos/internal/restorebinding"
	"ur-backupos/internal/sourceprofile"
	"ur-backupos/internal/state"
)

func newSourceAdapterFixture(t *testing.T, wrongProgram bool) adapterFixture {
	return newSourceAdapterFixtureWithTargets(t, wrongProgram, false)
}
func newSourceAdapterFixtureWithTargets(t *testing.T, wrongProgram, targets bool) adapterFixture {
	t.Helper()
	return sourceAdapterFixtureOptions(t, wrongProgram, targets, false, false)
}
func newSourceAdapterFixtureWithRestoreJobs(t *testing.T) adapterFixture {
	t.Helper()
	return sourceAdapterFixtureOptions(t, false, true, true, false)
}
func sourceAdapterFixtureOptions(t *testing.T, wrongProgram, targets, restoreJobs, literal bool) adapterFixture {
	return sourceAdapterFixtureCatalogOptions(t, wrongProgram, targets, restoreJobs, literal, false)
}
func sourceAdapterFixtureCatalogOptions(t *testing.T, wrongProgram, targets, restoreJobs, literal, catalog bool) adapterFixture {
	t.Helper()
	launcher, digest := os.Getenv("URBACKUPOS_NATIVE_SOURCE_EXEC_BIN"), os.Getenv("URBACKUPOS_NATIVE_SOURCE_EXEC_SHA256")
	if launcher == "" || digest == "" {
		t.Skip("explicit pinned source launcher required")
	}
	f := newAdapterFixture(t, true)
	if err := f.adapter.Close(); err != nil {
		t.Fatal(err)
	}
	cfg := f.config
	cfg.RestoreTargets = targets
	cfg.CatalogJobs = catalog
	cfg.RestoreJobs = restoreJobs
	cfg.RestoreLiteralV2 = literal
	cfg.Bindings = append([]native.Binding(nil), cfg.Bindings...)
	cfg.RuntimeDirectory = filepath.Join(f.lab.root, "source-owner-journal")
	cfg.SourceProcess = &native.SourceProcessConfig{Binary: launcher, SHA256: digest, ScratchDirectory: filepath.Join(f.lab.root, "source-owner-scratch"), MaximumMillis: 60000}
	if wrongProgram {
		cfg.SourceProcess.Binary = f.lab.bin
		cfg.SourceProcess.SHA256 = native.LinuxAMD64Digest
	}
	b := &cfg.Bindings[0]
	b.SourceProfileDirectory = filepath.Join(f.lab.root, "source-owner-profile")
	profile := sourceprofile.Profile{Format: 1, PolicyID: b.PolicyID, SourceID: b.SourceID, RepositoryID: b.RepositoryID, Root: b.SourcePath, Consistency: "live-files", ExplicitLive: true, Paths: []string{"."}}
	binding := agentwire.Binding{SourceID: b.SourceID, RepositoryID: b.RepositoryID, PolicyIDs: []string{b.PolicyID}}
	if err := sourceprofile.Initialize(b.SourceProfileDirectory, profile, binding, []string{cfg.RuntimeDirectory, cfg.SourceProcess.ScratchDirectory, cfg.Store.Directory(), cfg.VaultIdentity, b.RepositoryPath}); err != nil {
		t.Fatal(err)
	}
	files, err := privatefs.ReadBundle(b.SourceProfileDirectory, "agent-source-profile-v1", []string{"profile.json"})
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(files["profile.json"])
	b.SourceProfileSHA256 = hex.EncodeToString(sum[:])
	if targets {
		parent := filepath.Join(f.lab.root, "restore-parent")
		if err := os.Mkdir(parent, 0700); err != nil {
			t.Fatal(err)
		}
		profile := filepath.Join(f.lab.root, "restore-bindings")
		protected := []string{cfg.Store.Directory(), cfg.VaultIdentity, cfg.RuntimeDirectory, b.SourcePath, b.RepositoryPath, cfg.SourceProcess.ScratchDirectory, b.SourceProfileDirectory, cfg.Binary, cfg.SourceProcess.Binary}
		if err := restorebinding.Initialize(profile, []restorebinding.Registration{{ID: "restore-volume", PolicyID: b.PolicyID, SourceID: b.SourceID, RepositoryID: b.RepositoryID, Root: parent}}, protected); err != nil {
			t.Fatal(err)
		}
		registry, err := restorebinding.Open(profile, protected)
		if err != nil {
			t.Fatal(err)
		}
		destination, err := registry.Lookup("restore-volume", b.PolicyID)
		if err != nil {
			t.Fatal(err)
		}
		cfg.RestoreDestinations = []restorebinding.Binding{destination}
	}
	adapter, err := native.Initialize(context.Background(), cfg)
	if err != nil {
		t.Fatal("source owner initialization", err)
	}
	t.Cleanup(func() { adapter.Close() })
	f.config, f.adapter = cfg, adapter
	return f
}

func TestNativeSourceOwnerRunnerReceiptCommitRestoreAndRestart(t *testing.T) {
	f := newSourceAdapterFixture(t, false)
	ctx := context.Background()
	if err := f.store.Enqueue(ctx, state.Job{ID: "source-owned", PolicyID: f.config.Bindings[0].PolicyID}); err != nil {
		t.Fatal(err)
	}
	runner := jobs.Runner{Store: f.store, Adapter: f.adapter, Workers: 1, OperationTimeout: time.Minute, LeaseDuration: 2 * time.Second}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- runner.Run(runCtx) }()
	stopped := false
	stop := func() {
		if stopped {
			return
		}
		stopped = true
		cancel()
		select {
		case err := <-done:
			if err != context.Canceled {
				t.Error("source runner shutdown", err)
			}
		case <-time.After(6 * time.Second):
			t.Error("source runner did not stop")
		}
	}
	t.Cleanup(stop)
	awaitNativeJob(t, f.store, "source-owned", "succeeded")
	stop()
	inventory, err := f.store.Inventory(ctx)
	if err != nil || len(inventory) != 1 || len(inventory[0].Reference) != 64 {
		t.Fatal("missing protected source completion", err)
	}
	reference := inventory[0].Reference
	source := f.config.Bindings[0].SourcePath
	want, err := manifest(source)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.adapter.Close(); err != nil {
		t.Fatal(err)
	}
	if err = f.store.Close(); err != nil {
		t.Fatal(err)
	}
	controller, err := state.Open(ctx, filepath.Join(f.lab.root, "controller"))
	if err != nil {
		t.Fatal(err)
	}
	defer controller.Close()
	cfg := f.config
	cfg.Store = controller
	again, err := native.Open(ctx, cfg)
	if err != nil {
		t.Fatal("source owner reopen", err)
	}
	defer again.Close()
	inventory, err = controller.Inventory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = again.Recover(ctx, inventory); err != nil {
		t.Fatal("source owner native recovery", err)
	}
	if err = os.Rename(source, filepath.Join(f.lab.root, "original-unavailable")); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(f.lab.root, "source-owned-restore")
	f.lab.run(t, 0, "restore", reference+":"+source, "--target", target, "--verify", "--overwrite", "never")
	got, err := manifest(target)
	if err != nil || !reflect.DeepEqual(want, got) {
		t.Fatal("source owner restore differs", err)
	}
	f.lab.run(t, 0, "check", "--read-data")
	t.Logf("common Runner/Vault/source profile/pinned supervisor private receipt/native protected commit, restart and isolated restore passed (%d manifest entries)", len(got))
}

func TestNativeSourceOwnerMissingReceiptPoisonsOwnerAndKeepsClaim(t *testing.T) {
	f := newSourceAdapterFixture(t, true)
	ctx := context.Background()
	if err := f.store.Enqueue(ctx, state.Job{ID: "missing-owner-receipt", PolicyID: f.config.Bindings[0].PolicyID}); err != nil {
		t.Fatal(err)
	}
	inv, err := f.store.Inventory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.adapter.Recover(ctx, inv); err != nil {
		t.Fatal(err)
	}
	c, err := f.store.ClaimNext(ctx, time.Now().UTC(), 1, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.adapter.Execute(ctx, c); err == nil {
		t.Fatal("wrong program without receipt accepted")
	}
	events, err := f.store.VaultAudit(ctx, state.LocalVaultCaller())
	if err != nil {
		t.Fatal(err)
	}
	if outcome, err := f.adapter.Inspect(ctx, c); err == nil || outcome.Quiescent || outcome.Status != state.Unknown {
		t.Fatal("missing receipt released uncertainty")
	}
	if err = f.adapter.Execute(ctx, c); err == nil {
		t.Fatal("poisoned owner repeated execution")
	}
	after, err := f.store.VaultAudit(ctx, state.LocalVaultCaller())
	if err != nil || !reflect.DeepEqual(events, after) {
		t.Fatal("poisoned owner released another secret", err)
	}
	current, err := f.store.InspectClaim(ctx, c, time.Now().UTC())
	if err != nil || current.State != "running" {
		t.Fatal("unconfirmed process released claim", err)
	}
	if err = f.adapter.Close(); err == nil {
		t.Fatal("uncertain owner reported clean close")
	}
	t.Log("missing private process receipt blocked inspect/re-execution without further Vault release; durable claim remains protected")
}

func TestNativeSourceOwnerPartialPointNeverBecomesSuccessful(t *testing.T) {
	f := newSourceAdapterFixture(t, false)
	ctx := context.Background()
	unreadable := filepath.Join(f.config.Bindings[0].SourcePath, "unreadable-source-owner.txt")
	if err := os.WriteFile(unreadable, []byte("synthetic unreadable source"), 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(unreadable, 0o600) })
	if err := f.store.Enqueue(ctx, state.Job{ID: "source-owned-partial", PolicyID: f.config.Bindings[0].PolicyID}); err != nil {
		t.Fatal(err)
	}
	runner := jobs.Runner{Store: f.store, Adapter: f.adapter, Workers: 1, OperationTimeout: time.Minute, LeaseDuration: 2 * time.Second}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- runner.Run(runCtx) }()
	stopped := false
	stop := func() {
		if stopped {
			return
		}
		stopped = true
		cancel()
		select {
		case err := <-done:
			if err != context.Canceled {
				t.Error("partial source runner shutdown", err)
			}
		case <-time.After(6 * time.Second):
			t.Error("partial source runner did not stop")
		}
	}
	t.Cleanup(stop)
	awaitNativeJob(t, f.store, "source-owned-partial", "failed")
	stop()
	inv, err := f.store.Inventory(ctx)
	if err != nil || len(inv) != 1 || inv[0].Attempt != 3 || inv[0].Reference != "" {
		t.Fatal("partial source snapshot became healthy", err)
	}
	var snapshots []snapshot
	if err = json.Unmarshal(f.lab.run(t, 0, "snapshots"), &snapshots); err != nil || len(snapshots) != 3 {
		t.Fatal("rejected source snapshots not retained", err)
	}
	if err = f.adapter.Close(); err != nil {
		t.Fatal("confirmed partial workers remained uncertain", err)
	}
	again, err := native.Open(ctx, f.config)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if err = again.Recover(ctx, inv); err != nil {
		t.Fatal("partial source inventory lost after reopen", err)
	}
	t.Log("three confirmed source exit-3 receipts retained native rejected points, bounded retries failed job without a healthy reference; reopen inventory preserved")
}

func TestNativeMissingSourceReceiptStopsCommonRunner(t *testing.T) {
	f := newSourceAdapterFixture(t, true)
	ctx := context.Background()
	if err := f.store.Enqueue(ctx, state.Job{ID: "fenced-source-runner", PolicyID: f.config.Bindings[0].PolicyID}); err != nil {
		t.Fatal(err)
	}
	limit, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	runner := jobs.Runner{Store: f.store, Adapter: f.adapter, Workers: 1, OperationTimeout: 10 * time.Second, LeaseDuration: 2 * time.Second}
	if err := runner.Run(limit); !errors.Is(err, jobs.ErrShutdown) {
		t.Fatal("unconfirmed source owner did not fence runner", err)
	}
	inventory, err := f.store.Inventory(ctx)
	if err != nil || len(inventory) != 1 || inventory[0].Attempt != 1 || inventory[0].State != "reconciling" || inventory[0].Reference != "" {
		t.Fatal("fenced runner repeated or released uncertain source", err)
	}
	t.Log("missing source process receipt persisted unknown/reconciling and stopped common Runner after one attempt")
}
