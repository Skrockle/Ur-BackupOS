package restic

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ur-backupos/internal/nativeexec"
)

func withEngines(t *testing.T, list []nativeexec.Restic, versions ...string) {
	t.Helper()
	oldEngines, oldReadable := engines, readable
	t.Cleanup(func() { engines, readable = oldEngines, oldReadable })
	engines, readable = list, versions
}

func TestRuntimeKeepsTheEngineItWasCreatedWith(t *testing.T) {
	old, next := nativeexec.Restic{Version: "1.0", Digest: strings.Repeat("1", 64)}, nativeexec.Restic{Version: "2.0", Digest: strings.Repeat("2", 64)}
	cfg, _, _ := destinationFixture(t)
	if _, err := runtimeEngine(cfg.RuntimeDirectory); err == nil {
		t.Fatal("missing runtime has an engine")
	}
	of := func(e nativeexec.Restic) runtimeManifest {
		return runtimeManifest{Format: 1, Instance: strings.Repeat("a", 32), EngineVersion: e.Version, EngineDigest: e.Digest}
	}
	root, guard, err := openRuntime(cfg, of(old), true)
	if err != nil {
		t.Fatal(err)
	}
	guard.Close()
	root.Close()
	withEngines(t, []nativeexec.Restic{next, old})
	pin, err := runtimeEngine(cfg.RuntimeDirectory)
	if err != nil || pin != old {
		t.Fatal(pin, err)
	}
	if root, guard, err = openRuntime(cfg, of(pin), false); err != nil {
		t.Fatal(err)
	}
	guard.Close()
	root.Close()
	if _, _, err = openRuntime(cfg, of(next), false); err == nil {
		t.Fatal("runtime opened with an engine it does not name")
	}
	// Version and digest belong together, and a dropped engine is refused.
	for _, list := range [][]nativeexec.Restic{{next}, {next, {Version: "1.1", Digest: old.Digest}}, {next, {Version: old.Version, Digest: next.Digest}}} {
		engines = list
		if pin, err := runtimeEngine(cfg.RuntimeDirectory); !errors.Is(err, errForeignEngine) || pin != (nativeexec.Restic{}) {
			t.Fatal(list, pin, err)
		}
	}
	if err = os.WriteFile(filepath.Join(cfg.RuntimeDirectory, "config", runtimeFile), []byte(`{"engine_version":"2.0"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err = runtimeEngine(cfg.RuntimeDirectory); err == nil {
		t.Fatal("changed record accepted", err)
	}
}

func TestBackupsOfOlderEnginesStayReadable(t *testing.T) {
	list := func(version string) []byte {
		return []byte(`[{"id":"` + strings.Repeat("a", 64) + `","tree":"` + strings.Repeat("b", 64) + `","time":"2026-12-27T00:00:00Z","paths":["/data"],"hostname":"source","tags":["a","b","c","d"],"program_version":"` + version + `"}]`)
	}
	withEngines(t, engines, "2.0", "1.0")
	for version, want := range map[string]bool{"restic 2.0": true, "restic 1.0": true, "restic 1.1": false, "1.0": false, "": false, "restic 2.0 ": false} {
		if out, err := parseSnapshots(list(version)); (err == nil && len(out) == 1) != want {
			t.Error(version, err)
		}
	}
}

func TestEveryEngineWritesReadableBackups(t *testing.T) {
	seen := map[string]bool{}
	for _, e := range engines {
		if !digestID(e.Digest) || seen[e.Digest] || !readableVersion("restic "+e.Version) {
			t.Error(e)
		}
		seen[e.Digest] = true
	}
	if engines[0].Digest != LinuxAMD64Digest || engines[0].Version != Version {
		t.Error("first engine is not the current one")
	}
}
