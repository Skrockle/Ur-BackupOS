//go:build linux && amd64

package nativelab

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/jobs"
	native "ur-backupos/internal/restic"
	"ur-backupos/internal/state"
)

// Hold the actual repository snapshot and Store.Resolve boundary separately.
// Reopen the two native owners without any guest or process interruption.
func TestAP36NativeS3JobCommitBoundary(t *testing.T) {
	if os.Getenv("URBACKUPOS_AP36_JOB_BOUNDARY") != "1" {
		t.Skip("explicit AP36 boundary probe not selected")
	}
	env := newS3AdapterlaufEnv(t)
	if env.endpoint != "https://127.0.0.1:9112" || !strings.HasPrefix(env.bucket, "ap36-jobboundary-") {
		t.Fatal("isolated AP36 job bucket and guest-local TLS required")
	}
	for _, commit := range []bool{false, true} {
		name := "before-job-commit"
		if commit {
			name = "after-job-commit"
		}
		t.Run(name, func(t *testing.T) {
			f, repo := newS3JobFixture(t, env)
			ctx := context.Background()
			binding := f.config.Bindings[0]
			if err := f.store.Enqueue(ctx, state.Job{ID: "ap36-boundary", PolicyID: binding.PolicyID}); err != nil {
				t.Fatal(err)
			}
			writeState := func(store *state.Store, want string, ref string) {
				t.Helper()
				inv, err := store.Inventory(ctx)
				if err != nil || len(inv) != 1 || inv[0].State != want || inv[0].Reference != ref || inv[0].Attempt != 1 {
					t.Fatalf("job boundary differs from %s (attempt 1)", want)
				}
			}
			points := func() []string {
				t.Helper()
				var records []struct {
					ID string `json:"id"`
				}
				if err := json.Unmarshal(s3ResticRun(t, env, f.lab, repo, "snapshots"), &records); err != nil {
					t.Fatal("snapshot inventory unavailable")
				}
				ids := make([]string, 0, len(records))
				for _, r := range records {
					ids = append(ids, r.ID)
				}
				return ids
			}
			if len(points()) != 0 {
				t.Fatal("repository not empty at start")
			}
			inv, err := f.store.Inventory(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if err = f.adapter.Recover(ctx, inv); err != nil {
				t.Fatal(err)
			}
			claim, err := f.store.ClaimNext(ctx, time.Now().UTC(), 1, time.Minute)
			if err != nil {
				t.Fatal(err)
			}
			if err = f.adapter.Execute(ctx, claim); err != nil {
				t.Fatal(err)
			}
			out, err := f.adapter.Inspect(ctx, claim)
			if err != nil || out.Status != state.Committed || !out.Quiescent || len(out.Reference) != 64 {
				t.Fatal("native commit not proven", err)
			}
			writeState(f.store, "running", "")
			if !reflect.DeepEqual(points(), []string{out.Reference}) {
				t.Fatal("backend snapshot does not match native result")
			}
			if commit {
				if err = f.store.Resolve(ctx, claim, time.Now().UTC(), out); err != nil {
					t.Fatal(err)
				}
				writeState(f.store, "succeeded", out.Reference)
			}
			t.Logf("boundary=%s independently observed backend snapshot=%s", name, out.Reference)
			if dir := os.Getenv("URBACKUPOS_AP36_CUT_DIR"); dir != "" {
				ap36HoldBoundary(t, f, name, repo, out.Reference, dir)
				return
			}
			if err = f.adapter.Close(); err != nil {
				t.Fatal(err)
			}
			if err = f.store.Close(); err != nil {
				t.Fatal(err)
			}
			verifyAP36Reopen(t, f, env, repo, out.Reference)
		})
	}
}

func verifyAP36Reopen(t *testing.T, f adapterFixture, env s3AdapterlaufEnv, repo, reference string) {
	t.Helper()
	ctx := context.Background()
	binding := f.config.Bindings[0]
	writeState := func(store *state.Store, want string, ref string) {
		t.Helper()
		inv, err := store.Inventory(ctx)
		if err != nil || len(inv) != 1 || inv[0].State != want || inv[0].Reference != ref || inv[0].Attempt != 1 {
			t.Fatalf("job boundary differs from %s (attempt 1)", want)
		}
	}
	points := func() []string {
		t.Helper()
		var records []struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(s3ResticRun(t, env, f.lab, repo, "snapshots"), &records); err != nil {
			t.Fatal("snapshot inventory unavailable")
		}
		ids := make([]string, 0, len(records))
		for _, r := range records {
			ids = append(ids, r.ID)
		}
		return ids
	}

	store, err := state.Open(ctx, filepath.Join(f.lab.root, "controller"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	cfg := f.config
	cfg.Store = store
	adapter, err := native.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer adapter.Close()
	// A previously succeeded row does not prove startup completed. Wait
	// for real backend inventory and planning before stopping the runner.
	runner := &jobs.Runner{Store: store, Adapter: adapter, Workers: 1, OperationTimeout: time.Minute}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- runner.Run(runCtx) }()
	select {
	case <-runner.Ready():
	case err := <-done:
		t.Fatal("runner exited before inventory", err)
	case <-time.After(time.Minute):
		t.Fatal("runner inventory did not finish")
	}
	awaitNativeJob(t, store, "ap36-boundary", "succeeded")
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal("runner shutdown", err)
		}
	case <-time.After(7 * time.Second):
		t.Fatal("runner did not stop")
	}
	writeState(store, "succeeded", reference)
	if !reflect.DeepEqual(points(), []string{reference}) {
		t.Fatal("reopen duplicated or lost the native snapshot")
	}
	s3ResticRun(t, env, f.lab, repo, "check", "--read-data")
	target := filepath.Join(f.lab.root, "boundary-restore")
	s3ResticRestore(t, env, f.lab, repo, reference, target)
	want, err := manifest(binding.SourcePath)
	if err != nil {
		t.Fatal(err)
	}
	got, err := manifest(target)
	if err != nil || !reflect.DeepEqual(want, got) {
		t.Fatal("isolated S3 restore differs", err)
	}
	t.Logf("reopen kept attempt=1 and exactly the original snapshot; repository check and isolated restore passed (%d manifest entries)", len(got))
}
