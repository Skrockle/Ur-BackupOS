package restic

import (
	"path/filepath"
	"testing"
	"ur-backupos/internal/state"
)

func TestAutomaticRestoreRequiresPinnedOptInAndCompleteCapabilities(t *testing.T) {
	cfg, b, base := destinationFixture(t)
	cfg.RestoreJobs = true
	pins, err := restoreDestinationPins(cfg)
	if err != nil {
		t.Fatal(err)
	}
	manifest := runtimeManifest{Format: 1, RestoreTargets: true, RestoreJobs: true, RestoreDestinations: pins}
	a := &Adapter{config: cfg, manifest: manifest, bindings: map[string]Binding{cfg.Bindings[0].PolicyID: cfg.Bindings[0]}}
	scope := a.ClaimScope()
	if scope.Validate() != nil || len(scope.Kinds) != 2 || len(scope.Restores) != 1 || scope.Restores[0].DestinationDigest != b.Fingerprint() || scope.Restores[0].Selection != state.RestoreWholeRoot {
		t.Fatal("restore capabilities unavailable", scope)
	}
	scope.Restores[0].DestinationDigest = ""
	if a.ClaimScope().Restores[0].DestinationDigest != b.Fingerprint() {
		t.Fatal("caller changed private capabilities")
	}
	root, guard, err := openRuntime(cfg, manifest, true)
	if err != nil {
		t.Fatal(err)
	}
	guard.Close()
	root.Close()
	changed := manifest
	changed.RestoreJobs = false
	if root, guard, err := openRuntime(cfg, changed, false); err == nil {
		guard.Close()
		root.Close()
		t.Fatal("restore jobs silently downgraded")
	}
	cfg.RestoreTargets = false
	if _, err := restoreDestinationPins(cfg); err == nil {
		t.Fatal("automatic jobs bypassed target opt-in")
	}
	cfg.RestoreTargets = true
	cfg.Bindings = append(cfg.Bindings, Binding{PolicyID: "weekly", SourceID: "other", RepositoryID: "other-repo", SourcePath: filepath.Join(base, "other-source"), RepositoryPath: filepath.Join(base, "other-repo")})
	if _, err := restoreDestinationPins(cfg); err == nil {
		t.Fatal("policy without pinned destination advertised restore jobs")
	}
	a.config.RestoreJobs = false
	if scope := a.ClaimScope(); len(scope.Kinds) != 1 || scope.Kinds[0] != "backup" || len(scope.Restores) != 0 {
		t.Fatal("default scope widened")
	}
}
