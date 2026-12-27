//go:build linux && amd64

package nativelab

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
	native "ur-backupos/internal/restic"
	"ur-backupos/internal/restorebinding"
	"ur-backupos/internal/state"
)

func TestNativeRestoreRuntimePinsDestinationsAcrossReopen(t *testing.T) {
	f := newSourceAdapterFixtureWithTargets(t, false, true)
	ctx := context.Background()
	inventory, err := f.store.Inventory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.adapter.Recover(ctx, inventory); err != nil {
		t.Fatal(err)
	}
	if err := f.store.Enqueue(ctx, state.Job{ID: "destination-point", PolicyID: "lab-daily"}); err != nil {
		t.Fatal(err)
	}
	pointClaim, err := f.store.ClaimNext(ctx, time.Now().UTC(), 1, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.adapter.Execute(ctx, pointClaim); err != nil {
		t.Fatal(err)
	}
	outcome, err := f.adapter.Inspect(ctx, pointClaim)
	if err != nil || outcome.Status != state.Committed || !outcome.Quiescent {
		t.Fatal("point unavailable", err)
	}
	if err := f.store.Resolve(ctx, pointClaim, time.Now().UTC(), outcome); err != nil {
		t.Fatal(err)
	}
	if err := f.adapter.Close(); err != nil {
		t.Fatal(err)
	}
	original := f.config.RestoreDestinations[0]
	parent := filepath.Join(f.lab.root, "unregistered-parent")
	if err := os.Mkdir(parent, 0700); err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(f.lab.root, "unregistered-profile")
	protected := []string{f.store.Directory(), f.config.RuntimeDirectory, f.config.VaultIdentity, f.lab.repo}
	if err := restorebinding.Initialize(profile, []restorebinding.Registration{{ID: original.ID(), PolicyID: original.PolicyID(), SourceID: original.SourceID(), RepositoryID: original.RepositoryID(), Root: parent}}, protected); err != nil {
		t.Fatal(err)
	}
	registry, err := restorebinding.Open(profile, protected)
	if err != nil {
		t.Fatal(err)
	}
	foreign, err := registry.Lookup(original.ID(), original.PolicyID())
	if err != nil {
		t.Fatal(err)
	}
	secretEvents := func(events []state.VaultEvent) []state.VaultEvent {
		var releases []state.VaultEvent
		for _, event := range events {
			if event.Action == "secret.released" {
				releases = append(releases, event)
			}
		}
		return releases
	}
	released := func() []state.VaultEvent {
		t.Helper()
		events, err := f.store.VaultAudit(ctx, state.LocalVaultCaller())
		if err != nil {
			t.Fatal(err)
		}
		return secretEvents(events)
	}
	before := released()
	for _, destinations := range [][]restorebinding.Binding{nil, {foreign}, {original, original}} {
		cfg := f.config
		cfg.RestoreDestinations = destinations
		if adapter, err := native.Open(ctx, cfg); err == nil {
			adapter.Close()
			t.Fatal("runtime rebound to altered private destinations")
		}
	}
	root := filepath.Join(f.lab.root, "restore-parent")
	old := root + "-original"
	if err := os.Rename(root, old); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	if adapter, err := native.Open(ctx, f.config); err == nil {
		adapter.Close()
		t.Fatal("runtime adopted replacement destination parent")
	}
	if err := os.Remove(root); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(old, root); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, released()) {
		t.Fatal("altered destination binding released secret")
	}
	again, err := native.Open(ctx, f.config)
	if err != nil {
		t.Fatal("original private destination unavailable", err)
	}
	defer again.Close()
	// Config slices belong to the caller; the live owner retains its own values.
	f.config.RestoreDestinations[0] = foreign
	inventory, err = f.store.Inventory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := again.Recover(ctx, inventory); err != nil {
		t.Fatal(err)
	}
	// Reopening with the original binding reads the repository as local owner.
	before = released()
	request := state.RestoreRequest{ID: "foreign-destination-restore", PolicyID: "lab-daily", PointJobID: pointClaim.ID, PointReference: outcome.Reference, DestinationID: foreign.ID(), Paths: []string{"."}}
	if err := f.store.CreateRestoreRequest(ctx, state.LocalVaultCaller(), request, foreign); err != nil {
		t.Fatal("foreign private intent fixture", err)
	}
	claim, err := f.store.ClaimNext(ctx, time.Now().UTC(), 1, time.Minute)
	if err != nil || claim.ID == "" {
		t.Fatal("restore claim unavailable", err)
	}
	if _, err := again.QualifyRestorePoint(ctx, claim, foreign); err == nil {
		t.Fatal("foreign private intent released native point")
	}
	if box, err := again.PrepareRestoreTarget(ctx, claim, foreign); err == nil {
		box.Close()
		t.Fatal("foreign private profile became live authority")
	}
	if !reflect.DeepEqual(before, released()) {
		t.Fatal("destination rejection released secret")
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 0 {
		t.Fatal("rejection mutated original destination", err)
	}
	entries, err = os.ReadDir(parent)
	if err != nil || len(entries) != 0 {
		t.Fatal("rejection mutated foreign destination", err)
	}
	entries, err = os.ReadDir(f.config.RuntimeDirectory)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "restore-target-") {
			t.Fatal("foreign intent reserved restore journal")
		}
	}
	current, err := f.store.InspectClaim(ctx, claim, time.Now().UTC())
	if err != nil || current.Reference != "" || current.State != "running" {
		t.Fatal("foreign intent forged outcome", err)
	}
	t.Log("actual pinned SourceProcess runtime rejects missing/changed/duplicate private destinations and replacement root; exact original reopens and recovers; foreign binding creates no target and releases no secret")
}

// The free space gate refuses a critically full restore destination before
// any native work starts: the restore fails without creating a target box and
// healthy original copies are retained.
func TestNativeRestoreGateRefusesFullDestination(t *testing.T) {
	f := newSourceAdapterFixtureWithTargets(t, false, true)
	ctx := context.Background()
	inventory, err := f.store.Inventory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.adapter.Recover(ctx, inventory); err != nil {
		t.Fatal(err)
	}
	if err := f.store.Enqueue(ctx, state.Job{ID: "gate-point", PolicyID: "lab-daily"}); err != nil {
		t.Fatal(err)
	}
	pointClaim, err := f.store.ClaimNext(ctx, time.Now().UTC(), 1, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.adapter.Execute(ctx, pointClaim); err != nil {
		t.Fatal(err)
	}
	outcome, err := f.adapter.Inspect(ctx, pointClaim)
	if err != nil || outcome.Status != state.Committed || !outcome.Quiescent {
		t.Fatal("point unavailable", err)
	}
	if err := f.store.Resolve(ctx, pointClaim, time.Now().UTC(), outcome); err != nil {
		t.Fatal(err)
	}
	destination := f.config.RestoreDestinations[0]
	request := state.RestoreRequest{ID: "gate-restore", PolicyID: "lab-daily", PointJobID: pointClaim.ID, PointReference: outcome.Reference, DestinationID: destination.ID(), Paths: []string{"."}}
	if err := f.store.CreateRestoreRequest(ctx, state.LocalVaultCaller(), request, destination); err != nil {
		t.Fatal(err)
	}
	claim, err := f.store.ClaimNext(ctx, time.Now().UTC(), 1, time.Minute)
	if err != nil || claim.Kind != "restore" {
		t.Fatal("restore claim unavailable", err)
	}
	previous := native.MinRestoreFreeSpace
	native.MinRestoreFreeSpace = ^uint64(0)
	_, err = f.adapter.PrepareRestoreTarget(ctx, claim, destination)
	native.MinRestoreFreeSpace = previous
	if err == nil {
		t.Fatal("restore gate accepted a critically full destination")
	}
	// The refusal created no target box and left the destination intact. The
	// fixture's destination root is restore-parent under the lab root.
	entries, e := os.ReadDir(filepath.Join(f.lab.root, "restore-parent"))
	if e != nil {
		t.Fatal(e)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "restore-") {
			t.Fatal("gate refusal created a target box", entry.Name())
		}
	}
}
