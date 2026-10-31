//go:build linux && amd64

package nativelab

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
	"ur-backupos/internal/jobs"
	native "ur-backupos/internal/restic"
	"ur-backupos/internal/restorebinding"
	"ur-backupos/internal/state"
)

func TestNativeRestoreIntentPinsRealPointAndSurvivesControllerRestart(t *testing.T) {
	f := newSourceAdapterFixtureWithTargets(t, false, true)
	ctx := context.Background()
	if err := f.store.Enqueue(ctx, state.Job{ID: "intent-source-point", PolicyID: "lab-daily"}); err != nil {
		t.Fatal(err)
	}
	runner := &jobs.Runner{Store: f.store, Adapter: f.adapter, Workers: 1, OperationTimeout: time.Minute, LeaseDuration: 2 * time.Second}
	running, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- runner.Run(running) }()
	joined := false
	defer func() {
		cancel()
		if !joined {
			select {
			case <-done:
			case <-time.After(7 * time.Second):
				t.Error("native intent runner did not join")
			}
		}
	}()
	awaitNativeJob(t, f.store, "intent-source-point", "succeeded")
	inventory, err := f.store.Inventory(ctx)
	if err != nil || len(inventory) != 1 || len(inventory[0].Reference) != 64 {
		t.Fatal("real source point unavailable", err)
	}
	point := inventory[0].Reference
	source := f.config.Bindings[0].SourcePath
	want, err := manifest(source)
	if err != nil {
		t.Fatal(err)
	}
	parent := filepath.Join(f.lab.root, "restore-parent")
	if os.Mkdir(parent, 0700) != nil {
		t.Fatal("mkdir")
	}
	profile := filepath.Join(f.lab.root, "restore-bindings")
	protected := []string{f.store.Directory(), f.config.VaultIdentity, f.config.RuntimeDirectory, source, f.lab.repo, f.config.SourceProcess.ScratchDirectory, f.config.Bindings[0].SourceProfileDirectory}
	if err := restorebinding.Initialize(profile, []restorebinding.Registration{{ID: "restore-volume", PolicyID: "lab-daily", SourceID: "lab-source", RepositoryID: "lab-repo", Root: parent}}, protected); err != nil {
		t.Fatal(err)
	}
	registry, err := restorebinding.Open(profile, protected)
	if err != nil {
		t.Fatal(err)
	}
	binding, err := registry.Lookup("restore-volume", "lab-daily")
	if err != nil {
		t.Fatal(err)
	}
	request := state.RestoreRequest{ID: "restore-intent", PolicyID: "lab-daily", PointJobID: "intent-source-point", PointReference: point, DestinationID: binding.ID(), Paths: []string{"."}}
	if err := f.store.CreateRestoreRequest(ctx, state.LocalVaultCaller(), request, binding); err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case err := <-done:
		joined = true
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(7 * time.Second):
		t.Fatal("runner did not stop")
	}
	if err := f.adapter.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	controller, err := state.Open(ctx, filepath.Join(f.lab.root, "controller"))
	if err != nil {
		t.Fatal(err)
	}
	defer controller.Close()
	stored, err := controller.RestoreRequest(ctx, state.LocalVaultCaller(), request.ID)
	if err != nil || stored.PointReference != point || stored.DestinationDigest != binding.Fingerprint() || !reflect.DeepEqual(stored.Paths, []string{"."}) {
		t.Fatal("intent changed at restart", err)
	}
	inventory, err = controller.Inventory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, claim := range inventory {
		if claim.ID == request.ID {
			found = true
			if claim.State != "queued" || claim.Attempt != 0 || claim.Reference != "" || claim.ExecutionID != "" {
				t.Fatal("intent minted execution/completion")
			}
		}
	}
	if !found {
		t.Fatal("restore job missing")
	}
	entries, err := os.ReadDir(parent)
	if err != nil || len(entries) != 0 {
		t.Fatal("metadata intent wrote restore target", err)
	}
	cfg := f.config
	cfg.Store = controller
	owner, err := native.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	if err := owner.Recover(ctx, inventory); err != nil {
		t.Fatal("queued restore intent broke native backup inventory", err)
	}
	if err := os.Rename(source, filepath.Join(f.lab.root, "original-unavailable")); err != nil {
		t.Fatal(err)
	}
	// Explicit internal claim for qualification only: the adapter's advertised
	// work scope still excludes restore execution.
	claim, err := controller.ClaimNext(ctx, time.Now().UTC(), 1, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	qualified, err := owner.QualifyRestorePoint(ctx, claim, binding)
	if err != nil || qualified.SnapshotID() != point || qualified.PointJobID() != request.PointJobID {
		t.Fatal("native point qualification failed without original source", err)
	}
	if _, err := owner.QualifyRestorePoint(ctx, claim, restorebinding.Binding{}); err == nil {
		t.Fatal("unbound destination acquired point qualification")
	}
	var pointExecution string
	for _, job := range inventory {
		if job.ID == request.PointJobID {
			pointExecution = job.ExecutionID
		}
	}
	if pointExecution == "" {
		t.Fatal("point execution unavailable")
	}
	receipt := filepath.Join(cfg.RuntimeDirectory, "operations", pointExecution, "result")
	heldReceipt := filepath.Join(f.lab.root, "temporarily-unavailable-point-receipt")
	if err := os.Rename(receipt, heldReceipt); err != nil {
		t.Fatal(err)
	}
	_, rejected := owner.QualifyRestorePoint(ctx, claim, binding)
	if err := os.Rename(heldReceipt, receipt); err != nil {
		t.Fatal(err)
	}
	if rejected == nil {
		t.Fatal("native snapshot without completion receipt qualified")
	}
	if _, err := owner.QualifyRestorePoint(ctx, claim, binding); err != nil {
		t.Fatal("healthy point failed after receipt restored", err)
	}
	if err := controller.DeferUnstarted(ctx, claim, time.Now().UTC(), state.Outcome{JobID: claim.ID, ExecutionID: claim.ExecutionID, Status: state.Absent, Quiescent: true, NotStarted: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.QualifyRestorePoint(ctx, claim, binding); err == nil {
		t.Fatal("expired claim retained point qualification")
	}
	after, err := controller.Inventory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, job := range after {
		if job.ID == request.ID && (job.State != "queued" || job.Attempt != 0 || job.Reference != "" || job.ExecutionID != "") {
			t.Fatal("point observation changed restore completion or attempt")
		}
	}
	if entries, err := os.ReadDir(parent); err != nil || len(entries) != 0 {
		t.Fatal("point observation wrote destination", err)
	}
	// Independent readback of the persisted point, not execution/commit of the
	// queued restore job. Its future common native restore owner remains required.
	target := filepath.Join(f.lab.root, "independent-intent-readback")
	f.lab.run(t, 0, "restore", stored.PointReference+":"+source, "--target", target, "--verify", "--overwrite", "never")
	got, err := manifest(target)
	if err != nil || !reflect.DeepEqual(want, got) {
		t.Fatal("persisted intent does not identify original data", err)
	}
	t.Logf("actual SourceProcess/Runner/Vault/native commit -> private destination binding -> atomic schema-%d restore intent -> controller/adapter restart -> current claim/Vault/native point qualification without original source; missing receipt, unbound destination and returned claim rejected; independent %d-entry restore; restore job remains queued attempt 0, no target writes or fabricated restore commit", state.SchemaVersion, len(got))
	t.Run("exclusive-target-stage-and-recovery-fence", func(t *testing.T) {
		var current state.Claim
		var err error
		until := time.Now().Add(8 * time.Second)
		for time.Now().Before(until) {
			current, err = controller.ClaimNext(ctx, time.Now().UTC(), 1, time.Minute)
			if !errors.Is(err, state.ErrNoJob) {
				break
			}
			time.Sleep(25 * time.Millisecond)
		}
		if err != nil {
			t.Fatal(err)
		}
		box, err := owner.PrepareRestoreTarget(ctx, current, binding)
		if err != nil {
			t.Fatal("current claim/real point did not prepare exclusive box", err)
		}
		defer box.Close()
		fd, err := box.TakeFresh()
		if err != nil {
			t.Fatal(err)
		}
		fd.Close() // Qualification only: no restore process is started.
		if again, err := box.TakeFresh(); err == nil {
			again.Close()
			t.Fatal("same box supplied a second launch descriptor")
		}
		entries, err := os.ReadDir(parent)
		if err != nil || len(entries) != 1 || !entries[0].IsDir() {
			t.Fatal("exclusive target missing", err)
		}
		box.Close()
		if err := controller.DeferUnstarted(ctx, current, time.Now().UTC(), state.Outcome{JobID: current.ID, ExecutionID: current.ExecutionID, Status: state.Absent, Quiescent: true, NotStarted: true}); err != nil {
			t.Fatal(err)
		}
		if err := owner.Close(); err != nil {
			t.Fatal(err)
		}
		if err := controller.Close(); err != nil {
			t.Fatal(err)
		}
		reopened, err := state.Open(ctx, filepath.Join(f.lab.root, "controller"))
		if err != nil {
			t.Fatal(err)
		}
		defer reopened.Close()
		cfg.Store = reopened
		// Reopening the current backup-capable runtime still requires its source
		// profile. Restore-only runtime qualification remains a separate gate.
		if err := os.Rename(filepath.Join(f.lab.root, "original-unavailable"), source); err != nil {
			t.Fatal(err)
		}
		recovering, err := native.Open(ctx, cfg)
		if err != nil {
			t.Fatal(err)
		}
		defer recovering.Close()
		jobs, err := reopened.Inventory(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := recovering.Recover(ctx, jobs); !errors.Is(err, native.ErrUncertain) {
			t.Fatal("unfinished target stage bypassed global recovery barrier", err)
		}
		after, err := os.ReadDir(parent)
		if err != nil || len(after) != 1 || after[0].Name() != entries[0].Name() {
			t.Fatal("recovery altered target", err)
		}
		t.Log("actual adapter claim/Vault/native point qualification -> exclusive journaled box -> one live descriptor; no restore process/commit; pending target retained and recovery fenced even with queued job")
	})
}
