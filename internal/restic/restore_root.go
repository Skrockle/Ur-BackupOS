package restic

import (
	"context"
	"os"
	"path/filepath"
	"time"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/restorebinding"
	"ur-backupos/internal/state"
	"ur-backupos/internal/strictjson"
)

// RestoreRootObservation proves only this execution's root attributes. Children,
// content, recovery and the durable job outcome are separate completion gates.
type RestoreRootObservation struct{ ExecutionID, MetadataDigest string }
type restoreRootRecord struct {
	Format         int    `json:"format"`
	StartDigest    string `json:"start_digest"`
	ProcessDigest  string `json:"process_digest"`
	MetadataDigest string `json:"metadata_digest"`
}

// VerifyRestoreRootMetadata uses a private live execution, the current common
// claim/Vault owner and authenticated native point. It never commits a job.
// A reserved but incomplete root check is retained and may not be retried.
func (a *Adapter) VerifyRestoreRootMetadata(ctx context.Context, claim state.Claim, destination restorebinding.Binding, execution *RestoreExecution) (observation RestoreRootObservation, resultErr error) {
	if execution == nil {
		return observation, ErrUnavailable
	}
	execution.mu.Lock()
	defer execution.mu.Unlock()
	if !a.config.RestoreTargets || !a.manifest.RestoreTargets || execution.owner != a || execution.target == nil || !validRestoreStart(execution.start) || execution.observation.Error != "" || !execution.observation.Started || !execution.observation.Quiescent || execution.observation.Exit != 0 {
		return observation, ErrUnavailable
	}
	ctx, leave, err := a.enter(ctx)
	if err != nil {
		return observation, err
	}
	defer leave()
	current, err := a.config.Store.InspectClaim(ctx, claim, time.Now().UTC())
	start := execution.start
	if err != nil || current.Kind != "restore" || current.Reconciling || current.ID != start.JobID || current.PolicyID != start.PolicyID || current.ExecutionID != start.ExecutionID || current.Attempt != start.Attempt {
		return observation, ErrUnavailable
	}
	request, err := a.config.Store.RestoreRequest(ctx, state.LocalVaultCaller(), current.ID)
	b, ok := a.bindings[current.PolicyID]
	if err != nil || !ok || objectDigest(request) != start.IntentDigest || !destination.Valid() || destination.Check() != nil || request.DestinationID != destination.ID() || request.DestinationDigest != destination.Fingerprint() || destination.Fingerprint() != start.DestinationDigest || destination.PolicyID() != b.PolicyID || destination.SourceID() != b.SourceID || destination.RepositoryID() != b.RepositoryID || filepath.Dir(b.SourcePath) == b.SourcePath {
		return observation, ErrIdentity
	}
	a.mu.Lock()
	ready := a.recovered && !a.closed && len(a.active) == 0 && len(a.uncertain) == 0
	if ready {
		a.active[current.ExecutionID] = true
	}
	a.mu.Unlock()
	if !ready {
		return observation, ErrUncertain
	}
	defer func() { a.mu.Lock(); delete(a.active, current.ExecutionID); a.mu.Unlock() }()
	journal := filepath.Join(a.config.RuntimeDirectory, "restore-target-"+current.ExecutionID)
	if readRestoreStart(filepath.Join(journal, "start"), start) != nil {
		return observation, ErrUncertain
	}
	process, err := readRestoreProcess(filepath.Join(journal, "process"), start)
	if err != nil || process.Error != "" || !process.Quiescent || !process.Started || process.Exit != 0 {
		return observation, ErrUncertain
	}
	if _, err := os.Lstat(filepath.Join(journal, "root-check")); !os.IsNotExist(err) {
		return observation, ErrUncertain
	}
	if _, err := os.Lstat(filepath.Join(journal, "root-metadata")); !os.IsNotExist(err) {
		return observation, ErrUncertain
	}
	root, err := execution.target.Root()
	if err != nil {
		return observation, ErrIdentity
	}
	target, err := root.Open(".")
	if err != nil {
		return observation, ErrIdentity
	}
	defer target.Close()
	info, err := target.Stat()
	if err != nil {
		return observation, ErrIdentity
	}
	identity, err := privatefs.DirectoryIdentity(info)
	if err != nil || identity != start.TargetIdentity {
		return observation, ErrIdentity
	}
	pointJob, err := a.restorePointJob(ctx, b, request)
	if err != nil {
		return observation, err
	}
	reserved := false
	defer func() {
		if reserved && resultErr != nil {
			a.fenceRestore(current.ExecutionID)
			resultErr = ErrUncertain
		}
	}()
	resultErr = a.withPassword(ctx, current, b, func(password []byte) error {
		point, err := a.qualifyRestoreNative(ctx, b, request, pointJob, password)
		if err != nil {
			return err
		}
		if point.SnapshotID() != execution.plan.SnapshotID || point.digest != execution.plan.SnapshotDigest || restorePlanDigest(execution.plan) != start.PlanDigest {
			return ErrIdentity
		}
		native, err := a.engine.invoke(ctx, b, password, time.Time{}, "cat", "tree", point.SnapshotID()+":"+filepath.Dir(b.SourcePath))
		if !native.Quiet {
			a.fenceRestore(current.ExecutionID)
			return ErrUncertain
		}
		if err != nil {
			return err
		}
		metadata, err := parseRootMetadata(native.Stdout, filepath.Base(b.SourcePath))
		if err != nil {
			return err
		}
		if _, err := a.config.Store.InspectClaim(ctx, current, time.Now().UTC()); err != nil || destination.Check() != nil || ctx.Err() != nil {
			return ErrUnavailable
		}
		if _, err := execution.target.Root(); err != nil {
			return ErrIdentity
		}
		record := restoreRootRecord{1, objectDigest(start), objectDigest(process), objectDigest(metadata)}
		reserved = true
		if writeRestoreBundle(filepath.Join(journal, "root-check"), "restic-restore-root-check-v1", "root.json", record) != nil || readRestoreRoot(filepath.Join(journal, "root-check"), "restic-restore-root-check-v1", record) != nil {
			return ErrUncertain
		}
		if err := applyRootMetadata(target, metadata); err != nil {
			return err
		}
		if _, err := execution.target.Root(); err != nil {
			return ErrIdentity
		}
		if _, err := a.config.Store.InspectClaim(ctx, current, time.Now().UTC()); err != nil || destination.Check() != nil || ctx.Err() != nil {
			return ErrUnavailable
		}
		actual, err := rawSnapshots(b)
		if err != nil || actual[point.SnapshotID()] != point.digest || !nativeLocksAbsent(b) {
			return ErrUncertain
		}
		if writeRestoreBundle(filepath.Join(journal, "root-metadata"), "restic-restore-root-metadata-v1", "root.json", record) != nil || readRestoreRoot(filepath.Join(journal, "root-metadata"), "restic-restore-root-metadata-v1", record) != nil {
			return ErrUncertain
		}
		observation = RestoreRootObservation{current.ExecutionID, record.MetadataDigest}
		return nil
	})
	return observation, resultErr
}

func readRestoreRoot(path, kind string, expected restoreRootRecord) error {
	raw, err := readRestoreBundle(path, kind, "root.json")
	if err != nil {
		return err
	}
	var actual restoreRootRecord
	if strictjson.Decode(raw, &actual) != nil || actual != expected || actual.Format != 1 || !digestID(actual.StartDigest) || !digestID(actual.ProcessDigest) || !digestID(actual.MetadataDigest) {
		return ErrUncertain
	}
	return nil
}
