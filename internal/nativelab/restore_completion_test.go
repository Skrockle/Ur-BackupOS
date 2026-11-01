//go:build linux && amd64

package nativelab

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"ur-backupos/internal/jobs"
	"ur-backupos/internal/privatefs"
	native "ur-backupos/internal/restic"
	"ur-backupos/internal/restorebinding"
	"ur-backupos/internal/state"
)

func nativeRestoreCompletion(t *testing.T, f adapterFixture, claim state.Claim, destination restorebinding.Binding, e *native.RestoreExecution, mode string) {
	t.Helper()
	ctx := context.Background()
	journal := filepath.Join(f.config.RuntimeDirectory, "restore-target-"+claim.ExecutionID)
	if mode == "completion-changed-content" || mode == "completion-incomplete" {
		before, err := f.store.VaultAudit(ctx, state.LocalVaultCaller())
		if err != nil {
			t.Fatal(err)
		}
		if mode == "completion-incomplete" {
			if err := os.Mkdir(filepath.Join(journal, "completion"), 0700); err != nil {
				t.Fatal(err)
			}
		} else {
			root, err := e.Target()
			if err != nil {
				t.Fatal(err)
			}
			name := "synthetic-secret-as-backup-content.bin"
			info, err := root.Stat(name)
			if err != nil {
				t.Fatal(err)
			}
			file, err := root.OpenFile(name, os.O_WRONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := file.WriteAt([]byte{0}, 0); err != nil {
				file.Close()
				t.Fatal(err)
			}
			file.Close()
			if err := os.Chtimes(filepath.Join(root.Name(), name), info.ModTime(), info.ModTime()); err != nil {
				t.Fatal(err)
			}
		}
		outcome, err := f.adapter.CompleteRestore(ctx, claim, destination, e)
		if !errors.Is(err, native.ErrUncertain) || outcome.Status != state.Unknown || outcome.Reference != "" || outcome.Quiescent {
			t.Fatal("unverified completion accepted", mode, err)
		}
		current, err := f.store.InspectClaim(ctx, claim, time.Now().UTC())
		if err != nil || current.State != "running" || current.Reference != "" {
			t.Fatal("failed completion changed job", err)
		}
		power, err := f.store.PowerObservation(ctx, time.Now().UTC())
		if err != nil || power.Locks < 3 {
			t.Fatal("failed completion released locks", err)
		}
		if mode == "completion-incomplete" {
			after, err := f.store.VaultAudit(ctx, state.LocalVaultCaller())
			if err != nil || len(after) != len(before) {
				t.Fatal("incomplete completion released secret", err)
			}
		} else if _, err := os.Lstat(filepath.Join(journal, "completion")); !os.IsNotExist(err) {
			t.Fatal("changed contents produced completion prefix")
		}
		t.Log("actual post-verification completion refusal retained target/current claim/locks, no success outcome:", mode)
		return
	}
	if mode == "completion-current" {
		before, err := f.store.VaultAudit(ctx, state.LocalVaultCaller())
		if err != nil {
			t.Fatal(err)
		}
		for _, invalid := range []*native.RestoreExecution{nil, {}} {
			denied, err := f.adapter.CompleteRestore(ctx, claim, destination, invalid)
			if err == nil || denied.Status != state.Unknown || denied.Reference != "" {
				t.Fatal("unowned execution completed")
			}
		}
		wrong := claim
		wrong.ExecutionID = strings.Repeat("f", 32)
		denied, err := f.adapter.CompleteRestore(ctx, wrong, destination, e)
		if err == nil || denied.Status != state.Unknown {
			t.Fatal("wrong claim completed")
		}
		after, err := f.store.VaultAudit(ctx, state.LocalVaultCaller())
		if err != nil || len(before) != len(after) {
			t.Fatal("unowned completion released secret", err)
		}
	}
	var outcome state.Outcome
	if mode != "completion-verification-restart" && mode != "completion-lost-claim" {
		var err error
		outcome, err = f.adapter.CompleteRestore(ctx, claim, destination, e)
		if err != nil || outcome.Status != state.Committed || !outcome.Quiescent || len(outcome.Reference) != 64 || outcome.JobID != claim.ID || outcome.ExecutionID != claim.ExecutionID {
			t.Fatal("durable completion unavailable", err)
		}
		current, err := f.store.InspectClaim(ctx, claim, time.Now().UTC())
		if err != nil || current.State != "running" || current.Reference != "" {
			t.Fatal("adapter committed Store itself", err)
		}
		t.Log("actual protected completion exists after independent recheck; common Store job still running without reference")
	}
	if mode == "completion-current" {
		files, err := privatefs.ReadBundle(filepath.Join(journal, "completion"), "restic-restore-completion-v1", []string{"result.json"})
		if err != nil {
			t.Fatal(err)
		}
		var record struct {
			SourceTime time.Time `json:"source_time"`
			SnapshotID string    `json:"snapshot_id"`
		}
		if json.Unmarshal(files["result.json"], &record) != nil {
			t.Fatal("completion proof unreadable")
		}
		var saved struct {
			Time time.Time `json:"time"`
		}
		if json.Unmarshal(f.lab.run(t, 0, "cat", "snapshot", record.SnapshotID), &saved) != nil || saved.Time.IsZero() || !record.SourceTime.Equal(saved.Time) {
			t.Fatal("completion source time differs from native point")
		}
		inspected, err := f.adapter.Inspect(ctx, claim)
		if err != nil || inspected != outcome {
			t.Fatal("current protected completion inspection failed", err)
		}
		if err := f.store.Resolve(ctx, claim, time.Now().UTC(), inspected); err != nil {
			t.Fatal(err)
		}
	} else if mode == "completion-lost-claim" {
		if err := f.store.Resolve(ctx, claim, time.Now().UTC(), state.Outcome{JobID: claim.ID, ExecutionID: claim.ExecutionID, Status: state.Unknown}); err != nil {
			t.Fatal(err)
		}
		before, err := f.store.VaultAudit(ctx, state.LocalVaultCaller())
		if err != nil {
			t.Fatal(err)
		}
		denied, err := f.adapter.CompleteRestore(ctx, claim, destination, e)
		if err == nil || denied.Status != state.Unknown || denied.Reference != "" {
			t.Fatal("lost claim completed")
		}
		after, err := f.store.VaultAudit(ctx, state.LocalVaultCaller())
		if err != nil || len(before) != len(after) {
			t.Fatal("lost claim released secret", err)
		}
	}
	if mode == "completion-orphan-target" {
		parent, err := destination.OpenParent()
		if err != nil {
			t.Fatal(err)
		}
		err = parent.Mkdir("restore-"+strings.Repeat("0", 32), 0700)
		parent.Close()
		if err != nil {
			t.Fatal(err)
		}
	}
	if mode == "completion-corrupt-receipt" {
		path := filepath.Join(journal, "completion")
		files, err := privatefs.ReadBundle(path, "restic-restore-completion-v1", []string{"result.json"})
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]any
		if json.Unmarshal(files["result.json"], &fields) != nil {
			t.Fatal("completion fixture unreadable")
		}
		fields["snapshot_digest"] = strings.Repeat("f", 64)
		raw, err := json.Marshal(fields)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(path, filepath.Join(f.lab.root, "original-completion-receipt")); err != nil {
			t.Fatal(err)
		}
		if err := privatefs.CreateBundle(path, "restic-restore-completion-v1", map[string][]byte{"result.json": raw}); err != nil {
			t.Fatal(err)
		}
	}
	if mode == "completion-changed-restart" {
		root, err := e.Target()
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(root.Name(), "synthetic-secret-as-backup-content.bin")
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		file, err := os.OpenFile(path, os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		_, err = file.WriteAt([]byte{0}, 0)
		file.Close()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.Close(); err != nil {
		t.Fatal(err)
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
	cfg := f.config
	cfg.Store = controller
	owner, err := native.Open(ctx, cfg)
	if err != nil {
		t.Fatal("completed restore/source-independent reopen", err)
	}
	defer owner.Close()
	inventory, err := controller.Inventory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	recoveryErr := owner.Recover(ctx, inventory)
	if mode == "completion-orphan-target" || mode == "completion-corrupt-receipt" {
		if !errors.Is(recoveryErr, native.ErrUncertain) {
			t.Fatal("foreign/corrupt completion bypassed global barrier", recoveryErr)
		}
		power, err := controller.PowerObservation(ctx, time.Now().UTC())
		if err != nil || power.Locks < 3 || power.Reconciling != 1 {
			t.Fatal("blocked recovery released protection", err)
		}
		if _, err := os.Stat(journal); err != nil {
			t.Fatal("blocked recovery discarded journal", err)
		}
		t.Log("actual global recovery retained restore target/journal/locks and refused", mode)
		return
	}
	if recoveryErr != nil {
		t.Fatal("complete restore inventory blocked", mode, recoveryErr)
	}
	if mode != "completion-current" {
		oldObservation := outcome
		if oldObservation.JobID == "" {
			oldObservation = state.Outcome{JobID: claim.ID, ExecutionID: claim.ExecutionID, Status: state.Unknown}
		}
		if err := controller.Resolve(ctx, claim, time.Now().UTC(), oldObservation); err == nil {
			t.Fatal("old claim committed after restart")
		}
		var current state.Claim
		until := time.Now().Add(8 * time.Second)
		for time.Now().Before(until) {
			current, err = controller.ClaimNext(ctx, time.Now().UTC(), 1, time.Minute)
			if !errors.Is(err, state.ErrNoJob) {
				break
			}
			time.Sleep(25 * time.Millisecond)
		}
		if err != nil || !current.Reconciling || current.ExecutionID != claim.ExecutionID || current.Token == claim.Token {
			t.Fatal("fresh reconciliation claim unavailable", err)
		}
		inspected, err := owner.Inspect(ctx, current)
		if mode == "completion-changed-restart" {
			if !errors.Is(err, jobs.ErrAdapterFenced) || inspected.Status != state.Unknown || inspected.Reference != "" || inspected.Quiescent {
				t.Fatal("changed historical target produced success", err)
			}
			if err := controller.Resolve(ctx, current, time.Now().UTC(), inspected); err != nil {
				t.Fatal(err)
			}
			power, err := controller.PowerObservation(ctx, time.Now().UTC())
			if err != nil || power.Locks < 3 || power.Reconciling != 1 {
				t.Fatal("historical content refusal released protection", err)
			}
			t.Log("actual complete durable receipt did not substitute for new-claim native data check; changed historical target retained unknown/locks")
			return
		}
		if err != nil || inspected.Status != state.Committed || !inspected.Quiescent || len(inspected.Reference) != 64 {
			t.Fatal("historical restore completion not independently confirmed", err)
		}
		if outcome.Reference != "" && inspected.Reference != outcome.Reference {
			t.Fatal("durable reference changed at restart")
		}
		if err := controller.Resolve(ctx, current, time.Now().UTC(), inspected); err != nil {
			t.Fatal(err)
		}
	}
	jobs, err := controller.Inventory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, job := range jobs {
		if job.ID == claim.ID {
			found = job.State == "succeeded" && len(job.Reference) == 64
		}
	}
	power, err := controller.PowerObservation(ctx, time.Now().UTC())
	if err != nil || !found || power.Locks != 0 || power.Active != 0 || power.Reconciling != 0 {
		t.Fatal("restore completion did not atomically release common protection", err)
	}
	if mode == "completion-current" {
		// A completed historical box must not block a new isolated destination box.
		prior, err := controller.RestoreRequest(ctx, state.LocalVaultCaller(), claim.ID)
		if err != nil {
			t.Fatal(err)
		}
		request := state.RestoreRequest{ID: "next-completed-restore", PolicyID: claim.PolicyID, PointJobID: prior.PointJobID, PointReference: prior.PointReference, DestinationID: destination.ID(), Paths: []string{"."}}
		if err := controller.CreateRestoreRequest(ctx, state.LocalVaultCaller(), request, destination); err != nil {
			t.Fatal(err)
		}
		next, err := controller.ClaimNext(ctx, time.Now().UTC(), 1, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		if err := owner.Execute(ctx, next); err != nil {
			t.Fatal("shared Execute restore failed after historical completion", err)
		}
		inspected, err := owner.Inspect(ctx, next)
		if err != nil || inspected.Status != state.Committed || !inspected.Quiescent {
			t.Fatal("shared Inspect restore failed", err)
		}
		if err := controller.Resolve(ctx, next, time.Now().UTC(), inspected); err != nil {
			t.Fatal(err)
		}
		parent, err := destination.OpenParent()
		if err != nil {
			t.Fatal(err)
		}
		file, err := parent.Open(".")
		if err != nil {
			parent.Close()
			t.Fatal(err)
		}
		entries, err := file.ReadDir(-1)
		file.Close()
		parent.Close()
		if err != nil || len(entries) != 2 {
			t.Fatal("new restore reused historical target", err)
		}
	}
	t.Log("actual completion/restart/new claim -> fresh native data and metadata recheck -> common atomic Store success and lock release, without original source:", mode)
}
