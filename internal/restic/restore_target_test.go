package restic

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/restorebinding"
	"ur-backupos/internal/state"
	"ur-backupos/internal/testsupport"
)

func TestRestoreTargetStageRequiresPinnedRuntimeOptIn(t *testing.T) {
	if box, err := (&Adapter{}).PrepareRestoreTarget(context.Background(), state.Claim{}, restorebinding.Binding{}); err == nil {
		box.Close()
		t.Fatal("default adapter accepted restore target stage")
	}
	if !privatefs.Supported() {
		t.Skip("private runtime unsupported")
	}
	cfg := Config{RuntimeDirectory: filepath.Join(testsupport.TempDir(t), "runtime")}
	manifest := runtimeManifest{Format: 1, RestoreTargets: true}
	root, guard, err := openRuntime(cfg, manifest, true)
	if err != nil {
		t.Fatal(err)
	}
	guard.Close()
	root.Close()
	legacy := manifest
	legacy.RestoreTargets = false
	if root, guard, err := openRuntime(cfg, legacy, false); err == nil {
		guard.Close()
		root.Close()
		t.Fatal("runtime silently downgraded target capability")
	}
	root, guard, err = openRuntime(cfg, manifest, false)
	if err != nil {
		t.Fatal(err)
	}
	guard.Close()
	root.Close()
}

func TestRestoreTargetChecksActualAdapterRootsDespiteIncompleteRegistrationList(t *testing.T) {
	if !privatefs.Supported() {
		t.Skip("private filesystem unsupported")
	}
	ctx := context.Background()
	base := testsupport.TempDir(t)
	store, err := state.Initialize(ctx, filepath.Join(base, "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	target := filepath.Join(base, "destination")
	if err := os.Mkdir(target, 0700); err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(base, "profile")
	// The private registration omitted the runtime. The adapter still knows and
	// rejects its own actual protected roots before any destination mutation.
	if err := restorebinding.Initialize(profile, []restorebinding.Registration{{ID: "destination", PolicyID: "daily", SourceID: "source", RepositoryID: "repo", Root: target}}, []string{store.Directory()}); err != nil {
		t.Fatal(err)
	}
	registry, err := restorebinding.Open(profile, []string{store.Directory()})
	if err != nil {
		t.Fatal(err)
	}
	binding, err := registry.Lookup("destination", "daily")
	if err != nil {
		t.Fatal(err)
	}
	adapter := &Adapter{config: Config{Store: store, RuntimeDirectory: filepath.Join(target, "protected-runtime")}}
	if validateRestoreDestinationRoots(adapter.config, binding) == nil {
		t.Fatal("destination contained controller runtime")
	}
	adapter.config.RuntimeDirectory = filepath.Join(base, "separate-runtime")
	if err := validateRestoreDestinationRoots(adapter.config, binding); err != nil {
		t.Fatal("isolated root rejected", err)
	}
}

func TestRestoreTargetReservationRechecksJournalAfterPointObservation(t *testing.T) {
	if !privatefs.Supported() {
		t.Skip("private filesystem unsupported")
	}
	runtime := testsupport.TempDir(t)
	if err := os.Chmod(runtime, 0700); err != nil {
		t.Fatal(err)
	}
	adapter := &Adapter{config: Config{RuntimeDirectory: runtime}, recovered: true, active: map[string]bool{}}
	if !adapter.restoreTargetsAbsent() {
		t.Fatal("fixture")
	}
	// Another completed preparation can publish after the initial observation,
	// before this caller reaches its exclusive preparation reservation.
	if err := os.Mkdir(filepath.Join(runtime, "restore-target-previous"), 0700); err != nil {
		t.Fatal(err)
	}
	if adapter.reserveRestoreTarget("next") {
		t.Fatal("stale observation authorized second pending target")
	}
}
