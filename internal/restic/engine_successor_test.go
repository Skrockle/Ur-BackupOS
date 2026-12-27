package restic

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ur-backupos/internal/nativeexec"
	"ur-backupos/internal/privatefs"
)

func successorFixture(t *testing.T) (Config, runtimeManifest, runtimeManifest) {
	t.Helper()
	old, next := nativeexec.Restic{Version: "1.0", Digest: strings.Repeat("1", 64)}, nativeexec.Restic{Version: "2.0", Digest: strings.Repeat("2", 64)}
	withEngines(t, []nativeexec.Restic{next, old}, "2.0", "1.0")
	cfg, _, _ := destinationFixture(t)
	record := func(e nativeexec.Restic, launcher string) runtimeManifest {
		return runtimeManifest{Format: 1, Instance: strings.Repeat("a", 32), Bindings: cfg.Bindings, EngineVersion: e.Version, EngineDigest: e.Digest, SourceProcess: &SourceProcessConfig{Binary: "/tools/" + launcher, SHA256: strings.Repeat(launcher, 64), ScratchDirectory: "/scratch", MaximumMillis: 1}}
	}
	root, guard, err := openRuntime(cfg, record(old, "3"), true)
	if err != nil {
		t.Fatal(err)
	}
	guard.Close()
	root.Close()
	return cfg, record(old, "3"), record(next, "4")
}

func writeNext(t *testing.T, cfg Config, m runtimeManifest) {
	t.Helper()
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err = privatefs.CreateBundle(filepath.Join(cfg.RuntimeDirectory, runtimeNext), runtimeKind, map[string][]byte{runtimeFile: data}); err != nil {
		t.Fatal(err)
	}
}

func TestSuccessorIsPutInPlace(t *testing.T) {
	for _, interrupted := range []bool{false, true} {
		cfg, _, next := successorFixture(t)
		if err := TakeSuccessor(cfg.RuntimeDirectory); err != nil {
			t.Fatal(err)
		}
		p, err := ReadRuntimePrograms(cfg.RuntimeDirectory)
		if err != nil || !p.Outdated() || p.Launcher != strings.Repeat("3", 64) {
			t.Fatal(p, err)
		}
		writeNext(t, cfg, next)
		if interrupted {
			if err = os.Rename(filepath.Join(cfg.RuntimeDirectory, "config"), filepath.Join(cfg.RuntimeDirectory, "config-replaced-x")); err != nil {
				t.Fatal(err)
			}
		}
		if err = TakeSuccessor(cfg.RuntimeDirectory); err != nil {
			t.Fatal(err)
		}
		if p, err = ReadRuntimePrograms(cfg.RuntimeDirectory); err != nil || p.Outdated() || p.Launcher != strings.Repeat("4", 64) {
			t.Fatal(p, err)
		}
		kept, err := filepath.Glob(filepath.Join(cfg.RuntimeDirectory, "config-replaced-*"))
		if err != nil || len(kept) != 1 {
			t.Fatal("old record not kept", kept, err)
		}
		root, guard, err := openRuntime(cfg, next, false)
		if err != nil {
			t.Fatal(err)
		}
		guard.Close()
		root.Close()
	}
}

// Nothing but the programs may change, and nothing changes while an owner holds
// the runtime.
func TestSuccessorIsRefused(t *testing.T) {
	for name, change := range map[string]func(*runtimeManifest){
		"repository": func(m *runtimeManifest) {
			m.Bindings = append([]Binding(nil), m.Bindings...)
			m.Bindings[0].RepositoryPath = "/elsewhere"
		},
		"owner rule": func(m *runtimeManifest) {
			m.Bindings = append([]Binding(nil), m.Bindings...)
			m.Bindings[0].ServiceOwner = true
		},
		"instance":       func(m *runtimeManifest) { m.Instance = strings.Repeat("b", 32) },
		"scratch":        func(m *runtimeManifest) { m.SourceProcess.ScratchDirectory = "/elsewhere" },
		"unknown engine": func(m *runtimeManifest) { m.EngineDigest = strings.Repeat("9", 64) },
		"wrong pair":     func(m *runtimeManifest) { m.EngineVersion = "1.0" },
		"no launcher":    func(m *runtimeManifest) { m.SourceProcess = nil },
		"in use":         nil,
	} {
		t.Run(name, func(t *testing.T) {
			cfg, old, next := successorFixture(t)
			if change != nil {
				change(&next)
			} else {
				root, guard, err := openRuntime(cfg, old, false)
				if err != nil {
					t.Fatal(err)
				}
				defer root.Close()
				defer guard.Close()
			}
			writeNext(t, cfg, next)
			if TakeSuccessor(cfg.RuntimeDirectory) == nil {
				t.Fatal("accepted")
			}
			if p, err := ReadRuntimePrograms(cfg.RuntimeDirectory); err != nil || !p.Outdated() {
				t.Fatal("old record gone", p, err)
			}
		})
	}
}

// A half written record is no record.
func TestIncompleteSuccessorIsIgnored(t *testing.T) {
	cfg, _, next := successorFixture(t)
	writeNext(t, cfg, next)
	if err := os.Remove(filepath.Join(cfg.RuntimeDirectory, runtimeNext, ".complete")); err != nil {
		t.Fatal(err)
	}
	if err := TakeSuccessor(cfg.RuntimeDirectory); err != nil {
		t.Fatal(err)
	}
	if p, err := ReadRuntimePrograms(cfg.RuntimeDirectory); err != nil || !p.Outdated() {
		t.Fatal(p, err)
	}
}
