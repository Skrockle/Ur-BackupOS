//go:build linux && amd64

package nativelab

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"
	"ur-backupos/internal/jobs"
	"ur-backupos/internal/load"
	native "ur-backupos/internal/restic"
	"ur-backupos/internal/restorebinding"
	"ur-backupos/internal/state"
)

func runQualifiedNativeRunner(t *testing.T, store *state.Store, adapter *native.Adapter) func() {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	runner := &jobs.Runner{Store: store, Adapter: adapter, Workers: 1, OperationTimeout: time.Minute, LeaseDuration: 2 * time.Second}
	go func() { done <- runner.Run(ctx) }()
	var once sync.Once
	stop := func() {
		once.Do(func() {
			cancel()
			select {
			case err := <-done:
				if err != nil && !errors.Is(err, context.Canceled) {
					t.Error("common runner stopped unexpectedly", err)
				}
			case <-time.After(7 * time.Second):
				t.Error("common runner did not join")
			}
		})
	}
	t.Cleanup(stop)
	return stop
}
func TestNativeRunnerClaimsOnlyPinnedWholeRootRestores(t *testing.T) {
	for _, mode := range []string{"new-restore", "reconcile-completion"} {
		t.Run(mode, func(t *testing.T) {
			f := newSourceAdapterFixtureWithRestoreJobs(t)
			ctx := context.Background()
			want, err := manifest(f.config.Bindings[0].SourcePath)
			if err != nil {
				t.Fatal(err)
			}
			if err := f.store.Enqueue(ctx, state.Job{ID: "runner-restore-point", PolicyID: "lab-daily"}); err != nil {
				t.Fatal(err)
			}
			stop := runQualifiedNativeRunner(t, f.store, f.adapter)
			awaitNativeJob(t, f.store, "runner-restore-point", "succeeded")
			stop()
			inventory, err := f.store.Inventory(ctx)
			if err != nil || len(inventory) != 1 {
				t.Fatal("point inventory unavailable", err)
			}
			point := inventory[0]
			if err := f.adapter.Close(); err != nil {
				t.Fatal(err)
			}
			if err := f.store.Close(); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(f.config.Bindings[0].SourcePath, filepath.Join(f.lab.root, "runner-original-unavailable")); err != nil {
				t.Fatal(err)
			}
			store, err := state.Open(ctx, filepath.Join(f.lab.root, "controller"))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { store.Close() }()
			cfg := f.config
			cfg.Store = store
			owner, err := native.Open(ctx, cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { owner.Close() }()
			destination := cfg.RestoreDestinations[0]
			request := state.RestoreRequest{ID: "a-selective", PolicyID: "lab-daily", PointJobID: point.ID, PointReference: point.Reference, DestinationID: destination.ID(), Paths: []string{"docs"}}
			if err := store.CreateRestoreRequest(ctx, state.LocalVaultCaller(), request, destination); err != nil {
				t.Fatal(err)
			}
			if err := store.Enqueue(ctx, state.Job{ID: "b-legacy", PolicyID: "lab-daily", Kind: "restore"}); err != nil {
				t.Fatal(err)
			}
			parent := filepath.Join(f.lab.root, "runner-foreign-parent")
			if err := os.Mkdir(parent, 0700); err != nil {
				t.Fatal(err)
			}
			profile := filepath.Join(f.lab.root, "runner-foreign-profile")
			if err := restorebinding.Initialize(profile, []restorebinding.Registration{{ID: destination.ID(), PolicyID: destination.PolicyID(), SourceID: destination.SourceID(), RepositoryID: destination.RepositoryID(), Root: parent}}, []string{store.Directory()}); err != nil {
				t.Fatal(err)
			}
			registry, err := restorebinding.Open(profile, []string{store.Directory()})
			if err != nil {
				t.Fatal(err)
			}
			foreign, err := registry.Lookup(destination.ID(), destination.PolicyID())
			if err != nil {
				t.Fatal(err)
			}
			request.ID = "c-foreign"
			request.Paths = []string{"."}
			if err := store.CreateRestoreRequest(ctx, state.LocalVaultCaller(), request, foreign); err != nil {
				t.Fatal(err)
			}
			request.ID = "z-runner-supported"
			if err := store.CreateRestoreRequest(ctx, state.LocalVaultCaller(), request, destination); err != nil {
				t.Fatal(err)
			}
			if mode == "reconcile-completion" {
				inventory, err := store.Inventory(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if err := owner.Recover(ctx, inventory); err != nil {
					t.Fatal(err)
				}
				claim, err := store.ClaimNextObservedScoped(ctx, time.Now().UTC(), 1, time.Minute, load.Sample{}, owner.ClaimScope())
				if err != nil || claim.ID != request.ID {
					t.Fatal("scoped preparation selected unsupported work", err)
				}
				if err := owner.Execute(ctx, claim); err != nil {
					t.Fatal(err)
				}
				current, err := store.InspectClaim(ctx, claim, time.Now().UTC())
				if err != nil || current.State != "running" || current.Reference != "" {
					t.Fatal("adapter bypassed atomic Store completion", err)
				}
				if err := owner.Close(); err != nil {
					t.Fatal(err)
				}
				if err := store.Close(); err != nil {
					t.Fatal(err)
				}
				store, err = state.Open(ctx, filepath.Join(f.lab.root, "controller"))
				if err != nil {
					t.Fatal(err)
				}
				cfg.Store = store
				owner, err = native.Open(ctx, cfg)
				if err != nil {
					t.Fatal(err)
				}
			}
			stop = runQualifiedNativeRunner(t, store, owner)
			awaitNativeJob(t, store, request.ID, "succeeded")
			stop()
			inventory, err = store.Inventory(ctx)
			if err != nil {
				t.Fatal(err)
			}
			var restored state.Claim
			unsupported := 0
			for _, job := range inventory {
				if job.ID == request.ID {
					restored = job
				}
				if job.ID == "a-selective" || job.ID == "b-legacy" || job.ID == "c-foreign" {
					unsupported++
					if job.State != "queued" || job.Attempt != 0 || job.Token != "" || job.ExecutionID != "" || job.Reference != "" {
						t.Fatal("unsupported intent consumed an attempt or claim", job.ID)
					}
				}
			}
			if unsupported != 3 || restored.State != "succeeded" || len(restored.Reference) != 64 || restored.Attempt != 1 {
				t.Fatal("wrong common runner restore result")
			}
			power, err := store.PowerObservation(ctx, time.Now().UTC())
			if err != nil || power.Locks != 0 || power.Active != 0 || power.Reconciling != 0 {
				t.Fatal("common completion did not release shared locks", err)
			}
			root, err := destination.OpenParent()
			if err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(root.Name(), "restore-"+restored.ExecutionID)
			root.Close()
			got, err := manifest(target)
			if err != nil || !reflect.DeepEqual(want, got) {
				t.Fatal("automatic common runner restore differs from source manifest", err)
			}
			entries, err := os.ReadDir(parent)
			if err != nil || len(entries) != 0 {
				t.Fatal("unsupported foreign destination was mutated", err)
			}
			t.Log("actual common Runner backup -> controller/adapter restart and absent original -> scoped queue skips selective/legacy/foreign intents -> automatic private root restore or fresh-claim reconciliation -> product verification/durable completion/atomic Store success; independent manifest matches; unsupported attempts remain zero; locks released:", mode)
		})
	}
}
