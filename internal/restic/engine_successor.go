package restic

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"time"

	"ur-backupos/internal/nativeexec"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/strictjson"
)

// A runtime moves to the current engine in two steps
// (docs/architecture/2026-12-27-engine-succession.md): the running owner
// writes a new record beside the old one, the next start puts it in place.

const runtimeNext = "config.next"

// ErrSuccessorWaits: a new record exists that the start did not put in place.
var ErrSuccessorWaits = errors.New("prepared runtime record was not taken over")

// RuntimePrograms are the engine and the launcher an existing runtime names.
type RuntimePrograms struct{ Engine, Launcher string }

// Outdated reports whether the runtime waits for the current engine.
func (p RuntimePrograms) Outdated() bool { return p.Engine != engines[0].Digest }

// ReadRuntimePrograms reads the record of an existing runtime. An engine that
// this release does not know is refused.
func ReadRuntimePrograms(directory string) (RuntimePrograms, error) {
	pin, err := runtimeEngine(directory)
	if err != nil {
		return RuntimePrograms{}, err
	}
	m, err := readRuntimeRecord(filepath.Join(directory, "config"))
	if err != nil || m.SourceProcess == nil || !digestID(m.SourceProcess.SHA256) {
		return RuntimePrograms{}, ErrUnavailable
	}
	return RuntimePrograms{Engine: pin.Digest, Launcher: m.SourceProcess.SHA256}, nil
}

func readRuntimeRecord(path string) (m runtimeManifest, err error) {
	bundle, err := privatefs.ReadBundle(path, runtimeKind, []string{runtimeFile})
	if err == nil {
		err = strictjson.Decode(bundle[runtimeFile], &m)
	}
	return m, err
}

// succeeds reports whether next differs from old in nothing but the programs.
func succeeds(old, next runtimeManifest) bool {
	if old.SourceProcess == nil || next.SourceProcess == nil || !slices.Contains(engines, nativeexec.Restic{Version: next.EngineVersion, Digest: next.EngineDigest}) {
		return false
	}
	process := *next.SourceProcess
	process.Binary, process.SHA256 = old.SourceProcess.Binary, old.SourceProcess.SHA256
	next.EngineVersion, next.EngineDigest, next.SourceProcess = old.EngineVersion, old.EngineDigest, &process
	return reflect.DeepEqual(old, next)
}

// PrepareSuccessor writes the record for the current engine and its launcher.
// Before that both engines have to report every backup of every repository
// byte for byte alike: finished restores are bound to that report. The old
// record stays in force; this owner keeps working with it. audit runs last
// before the write; without it nothing is written.
func (a *Adapter) PrepareSuccessor(ctx context.Context, engineBinary, launcherBinary, launcherDigest string, audit func() error) error {
	ctx, leave, err := a.enter(ctx)
	if err != nil {
		return err
	}
	defer leave()
	directory := a.config.RuntimeDirectory
	next := filepath.Join(directory, runtimeNext)
	if _, err = os.Lstat(filepath.Join(next, ".complete")); err == nil {
		return ErrSuccessorWaits
	}
	if a.manifest.SourceProcess == nil || a.manifest.CatalogJobs {
		return ErrUnavailable // catalogs are bound to the whole record
	}
	manifest := a.manifest
	process := *manifest.SourceProcess
	process.Binary, process.SHA256 = launcherBinary, launcherDigest
	manifest.EngineVersion, manifest.EngineDigest, manifest.SourceProcess = engines[0].Version, engines[0].Digest, &process
	if manifest.EngineDigest == a.manifest.EngineDigest || !succeeds(a.manifest, manifest) {
		return ErrUnavailable
	}
	launcher, err := nativeexec.OpenBinary(launcherBinary, launcherDigest)
	if err != nil {
		return ErrUnavailable
	}
	launcher.Close()
	e, err := openEngine(engineBinary, engines[0].Digest, directory, a.guard)
	if err != nil {
		return err
	}
	defer e.binary.Close()
	for _, b := range manifest.Bindings {
		if err = a.sameReport(ctx, e, b); err != nil {
			return err
		}
	}
	data, err := json.Marshal(manifest)
	if err != nil {
		return err
	}
	if _, err = os.Lstat(next); err == nil { // an interrupted write
		if err = os.Rename(next, next+"-interrupted-"+runtimeStamp()); err != nil {
			return ErrUnavailable
		}
	}
	if err = audit(); err != nil {
		return err
	}
	return privatefs.CreateBundle(next, runtimeKind, map[string][]byte{runtimeFile: data})
}

func (a *Adapter) sameReport(ctx context.Context, next *engine, b Binding) error {
	password, creds := a.ownerPasswords[b.PolicyID], a.s3Owner[b.PolicyID]
	if !s3Repository(b) {
		return ErrUnavailable
	}
	if err := next.identityBefore(ctx, b, password, creds, time.Time{}); err != nil {
		return err
	}
	before, err := a.engine.snapshotsRaw(ctx, b, password, creds)
	if err != nil {
		return err
	}
	if _, err = next.snapshots(ctx, b, password, creds); err != nil {
		return err
	}
	got, err := next.snapshotsRaw(ctx, b, password, creds)
	if err != nil {
		return err
	}
	// A backup may have ended in between; then the caller tries again.
	after, err := a.engine.snapshotsRaw(ctx, b, password, creds)
	if err != nil || !maps.Equal(before, after) || !maps.Equal(before, got) {
		return ErrUncertain
	}
	return nil
}

// TakeSuccessor puts a complete new record in place before the runtime is
// opened. The old record stays beside it. Without a new record it does nothing;
// after an interruption it goes on.
func TakeSuccessor(directory string) error {
	current, next := filepath.Join(directory, "config"), filepath.Join(directory, runtimeNext)
	if _, err := os.Lstat(filepath.Join(next, ".complete")); os.IsNotExist(err) {
		return nil
	}
	if err := privateDirectory(directory); err != nil {
		return err
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return err
	}
	defer root.Close()
	guard, err := privatefs.Lock(root, "process.lock")
	if err != nil {
		return err
	}
	defer guard.Close()
	manifest, err := readRuntimeRecord(next)
	if err != nil {
		return err
	}
	if _, err = os.Lstat(current); err == nil {
		old, err := readRuntimeRecord(current)
		if err != nil {
			return err
		}
		if !succeeds(old, manifest) {
			return ErrIdentity
		}
		if err = os.Rename(current, current+"-replaced-"+runtimeStamp()); err != nil {
			return ErrUnavailable
		}
		if err = privatefs.SyncDirectory(directory); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return ErrUnavailable
	}
	if err = os.Rename(next, current); err != nil {
		return ErrUnavailable
	}
	return privatefs.SyncDirectory(directory)
}

func runtimeStamp() string { return time.Now().UTC().Format("20060102T150405.000000000") }
