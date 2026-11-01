package restic

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/restorebinding"
	"ur-backupos/internal/state"
	"ur-backupos/internal/testsupport"
)

func destinationFixture(t *testing.T) (Config, restorebinding.Binding, string) {
	t.Helper()
	if !privatefs.Supported() {
		t.Skip("private filesystem unsupported")
	}
	base := testsupport.TempDir(t)
	store, err := state.Initialize(context.Background(), filepath.Join(base, "state"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	cfg := Config{Store: store, RuntimeDirectory: filepath.Join(base, "runtime"), VaultIdentity: filepath.Join(base, "identity"), Binary: filepath.Join(base, "engine"), RestoreTargets: true, SourceProcess: &SourceProcessConfig{Binary: filepath.Join(base, "helper"), ScratchDirectory: filepath.Join(base, "scratch")}, Bindings: []Binding{{PolicyID: "daily", SourceID: "source", RepositoryID: "repo", SourcePath: filepath.Join(base, "source"), RepositoryPath: filepath.Join(base, "repo"), SourceProfileDirectory: filepath.Join(base, "source-profile")}}}
	b := makeDestination(t, base, "destination", "daily", "target")
	cfg.RestoreDestinations = []restorebinding.Binding{b}
	return cfg, b, base
}
func makeDestination(t *testing.T, base, id, policy, leaf string) restorebinding.Binding {
	t.Helper()
	root := filepath.Join(base, leaf)
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(base, "profile-"+id+"-"+policy+"-"+leaf)
	if err := restorebinding.Initialize(profile, []restorebinding.Registration{{ID: id, PolicyID: policy, SourceID: "source", RepositoryID: "repo", Root: root}}, []string{filepath.Join(base, "state")}); err != nil {
		t.Fatal(err)
	}
	r, err := restorebinding.Open(profile, []string{filepath.Join(base, "state")})
	if err != nil {
		t.Fatal(err)
	}
	b, err := r.Lookup(id, policy)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
func TestRestoreDestinationPinsRequireCompletePrivateScope(t *testing.T) {
	for _, mode := range []string{"valid", "missing", "disabled", "no-source", "zero", "duplicate", "unknown-policy", "foreign-source", "overlap", "root-alias", "id-alias", "replacement"} {
		t.Run(mode, func(t *testing.T) {
			cfg, b, base := destinationFixture(t)
			switch mode {
			case "missing":
				cfg.RestoreDestinations = nil
			case "disabled":
				cfg.RestoreTargets = false
			case "no-source":
				cfg.SourceProcess = nil
			case "zero":
				cfg.RestoreDestinations = []restorebinding.Binding{{}}
			case "duplicate":
				cfg.RestoreDestinations = append(cfg.RestoreDestinations, b)
			case "unknown-policy":
				cfg.Bindings[0].PolicyID = "other"
			case "foreign-source":
				cfg.Bindings[0].SourceID = "other"
			case "overlap":
				cfg.RuntimeDirectory = filepath.Join(base, "target", "runtime")
			case "root-alias":
				cfg.RestoreDestinations = append(cfg.RestoreDestinations, makeDestination(t, base, "alias", "daily", "target"))
			case "id-alias":
				cfg.Bindings = append(cfg.Bindings, Binding{PolicyID: "weekly", SourceID: "source", RepositoryID: "repo", SourcePath: filepath.Join(base, "source2"), RepositoryPath: filepath.Join(base, "repo2")})
				cfg.RestoreDestinations = append(cfg.RestoreDestinations, makeDestination(t, base, "destination", "weekly", "other-target"))
			case "replacement":
				if err := os.Rename(filepath.Join(base, "target"), filepath.Join(base, "old-target")); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(filepath.Join(base, "target"), 0700); err != nil {
					t.Fatal(err)
				}
			}
			pins, err := restoreDestinationPins(cfg)
			if mode == "valid" {
				if err != nil || len(pins) != 1 || pins[0].Digest != b.Fingerprint() {
					t.Fatal("valid pins", pins, err)
				}
			} else if err == nil {
				t.Fatal("unsafe destinations accepted", mode)
			}
		})
	}
	cfg, _, _ := destinationFixture(t)
	cfg.RestoreTargets = false
	cfg.RestoreDestinations = nil
	pins, err := restoreDestinationPins(cfg)
	if err != nil || len(pins) != 0 {
		t.Fatal("default runtime changed", err)
	}
}
func TestRestoreDestinationPinsBindManifestAndActualAdmission(t *testing.T) {
	cfg, b, base := destinationFixture(t)
	pins, err := restoreDestinationPins(cfg)
	if err != nil {
		t.Fatal(err)
	}
	manifest := runtimeManifest{Format: 1, RestoreTargets: true, RestoreDestinations: pins}
	root, guard, err := openRuntime(cfg, manifest, true)
	if err != nil {
		t.Fatal(err)
	}
	guard.Close()
	root.Close()
	legacy := manifest
	legacy.RestoreDestinations = nil
	if root, guard, err := openRuntime(cfg, legacy, false); err == nil {
		guard.Close()
		root.Close()
		t.Fatal("pinned runtime silently downgraded")
	}
	legacyConfig := cfg
	legacyConfig.RuntimeDirectory = filepath.Join(base, "legacy-runtime")
	root, guard, err = openRuntime(legacyConfig, legacy, true)
	if err != nil {
		t.Fatal(err)
	}
	guard.Close()
	root.Close()
	if root, guard, err := openRuntime(legacyConfig, manifest, false); err == nil {
		guard.Close()
		root.Close()
		t.Fatal("legacy target runtime silently upgraded")
	}
	other := makeDestination(t, base, "destination", "daily", "other-target")
	changed := manifest
	changed.RestoreDestinations = append([]restoreDestinationPin(nil), pins...)
	changed.RestoreDestinations[0].Digest = other.Fingerprint()
	if root, guard, err := openRuntime(cfg, changed, false); err == nil {
		guard.Close()
		root.Close()
		t.Fatal("changed destination manifest accepted")
	}
	a := &Adapter{config: cfg, manifest: manifest}
	if err := a.validateRestoreDestination(b); err != nil {
		t.Fatal("pinned destination rejected", err)
	}
	if a.validateRestoreDestination(other) == nil {
		t.Fatal("foreign private destination accepted")
	}
	before := append([]restoreDestinationPin(nil), pins...)
	cfg.RestoreDestinations = append(cfg.RestoreDestinations, other)
	if !reflect.DeepEqual(manifest.RestoreDestinations, before) {
		t.Fatal("pins mutated")
	}
}

func TestRestoreDestinationPinsAreDeterministicAndAllowExplicitSharedRoot(t *testing.T) {
	cfg, b, base := destinationFixture(t)
	second := makeDestination(t, base, "another", "daily", "second-target")
	cfg.RestoreDestinations = []restorebinding.Binding{b, second}
	first, err := restoreDestinationPins(cfg)
	if err != nil {
		t.Fatal(err)
	}
	cfg.RestoreDestinations = []restorebinding.Binding{second, b}
	reordered, err := restoreDestinationPins(cfg)
	if err != nil || !reflect.DeepEqual(first, reordered) {
		t.Fatal("order changed immutable authority", err)
	}
	cfg.Bindings = append(cfg.Bindings, Binding{PolicyID: "weekly", SourceID: "source", RepositoryID: "repo", SourcePath: filepath.Join(base, "weekly-source"), RepositoryPath: filepath.Join(base, "weekly-repo")})
	shared := makeDestination(t, base, "destination", "weekly", "target")
	cfg.RestoreDestinations = []restorebinding.Binding{b, shared}
	if pins, err := restoreDestinationPins(cfg); err != nil || len(pins) != 2 {
		t.Fatal("explicit same-ID shared root rejected", err)
	}
}
