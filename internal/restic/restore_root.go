package restic

import (
	"context"
	"os"
	"path/filepath"
	"time"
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
	op, release, err := a.openRestoreInspection(ctx, claim, destination, execution)
	if err != nil {
		return observation, err
	}
	defer release()
	ctx = op.ctx
	current, start, process, journal := op.claim, op.start, op.process, op.journal
	b, target := op.binding, op.target
	if _, err := os.Lstat(filepath.Join(journal, "root-check")); !os.IsNotExist(err) {
		return observation, ErrUncertain
	}
	if _, err := os.Lstat(filepath.Join(journal, "root-metadata")); !os.IsNotExist(err) {
		return observation, ErrUncertain
	}
	reserved := false
	defer func() {
		if reserved && resultErr != nil {
			a.fenceRestore(current.ExecutionID)
			resultErr = ErrUncertain
		}
	}()
	resultErr = a.withPassword(ctx, current, b, func(password []byte, creds *s3Credentials) error {
		point, err := a.qualifyRestoreInspection(op, execution, password, creds)
		if err != nil {
			return err
		}
		native, err := a.engine.invoke(ctx, b, password, creds, time.Time{}, "cat", "tree", point.SnapshotID()+":"+filepath.Dir(b.SourcePath))
		if !native.Quiet {
			a.fenceRestore(current.ExecutionID)
			return ErrUncertain
		}
		if err != nil {
			return err
		}
		metadata, err := parseOwnedRootMetadata(native.Stdout, filepath.Base(b.SourcePath), execution.plan.ServiceOwner)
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
		if err := applyOwnedRootMetadata(target, metadata, execution.plan.ServiceOwner); err != nil {
			return err
		}
		if _, err := execution.target.Root(); err != nil {
			return ErrIdentity
		}
		if _, err := a.config.Store.InspectClaim(ctx, current, time.Now().UTC()); err != nil || destination.Check() != nil || ctx.Err() != nil {
			return ErrUnavailable
		}
		actual, err := a.rawDigestsFor(ctx, b, password, creds)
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
	actual, err := loadRestoreRoot(path, kind)
	if err != nil || actual != expected {
		return ErrUncertain
	}
	return nil
}
func loadRestoreRoot(path, kind string) (restoreRootRecord, error) {
	raw, err := readRestoreBundle(path, kind, "root.json")
	if err != nil {
		return restoreRootRecord{}, err
	}
	var actual restoreRootRecord
	if strictjson.Decode(raw, &actual) != nil || actual.Format != 1 || !digestID(actual.StartDigest) || !digestID(actual.ProcessDigest) || !digestID(actual.MetadataDigest) {
		return actual, ErrUncertain
	}
	return actual, nil
}
