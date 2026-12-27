package restic

import (
	"context"
	"os"
	"path/filepath"
	"time"
	"ur-backupos/internal/restorebinding"
	"ur-backupos/internal/state"
)

type restoreCompletionRecord struct {
	Format             int       `json:"format"`
	StartDigest        string    `json:"start_digest"`
	ProcessDigest      string    `json:"process_digest"`
	RootDigest         string    `json:"root_digest"`
	CheckDigest        string    `json:"check_digest"`
	VerificationDigest string    `json:"verification_digest"`
	SnapshotID         string    `json:"snapshot_id"`
	SnapshotDigest     string    `json:"snapshot_digest"`
	TargetIdentity     string    `json:"target_identity"`
	SourceTime         time.Time `json:"source_time"`
	RestoreMillis      int64     `json:"restore_millis,omitempty"`
	// ServiceOwner: the target belongs to the service user. OwnersChanged and
	// ModesCleared count the entries, with the root, whose saved owner or
	// setuid, setgid or sticky bits are therefore not in the target.
	ServiceOwner  bool `json:"service_owner,omitempty"`
	OwnersChanged int  `json:"owners_changed,omitempty"`
	ModesCleared  int  `json:"modes_cleared,omitempty"`
}

func (r restoreCompletionRecord) ownerFields() int {
	n := 0
	for _, set := range []bool{r.ServiceOwner, r.OwnersChanged != 0, r.ModesCleared != 0} {
		if set {
			n++
		}
	}
	return n
}

func validRestoreTime(t time.Time) bool { return t.Year() >= 2000 && t.Year() < 2200 }
func decodeRestoreCompletion(raw []byte, s restoreStartRecord, p restoreProcessRecord, r restoreRootRecord, c restoreVerificationCheck, v restoreVerificationResult) (restoreCompletionRecord, error) {
	var done restoreCompletionRecord
	if decodeRestoreRecord(raw, &done, 10, 11, 12, 13, 14) != nil {
		return done, ErrUncertain
	}
	extra := done.ownerFields()
	if decodeRestoreRecord(raw, &done, 10+extra, 11+extra) != nil || !done.ServiceOwner && extra != 0 || done.OwnersChanged < 0 || done.OwnersChanged > c.Entries+1 || done.ModesCleared < 0 || done.ModesCleared > c.Entries+1 {
		return done, ErrUncertain
	}
	if done.Format == 1 {
		if done.RestoreMillis != 0 || decodeRestoreRecord(raw, &done, 10+extra) != nil {
			return done, ErrUncertain
		}
	} else if done.Format == 2 {
		if done.RestoreMillis < v.VerificationMillis || done.RestoreMillis < 0 || done.RestoreMillis > int64(7*24*time.Hour/time.Millisecond) {
			return done, ErrUncertain
		}
	} else {
		return done, ErrUncertain
	}
	if !validRestoreStart(s) || p.Format != 1 || r.Format != 1 || p.Error != "" || !p.Started || !p.Quiescent || p.Exit != 0 || p.StartDigest != objectDigest(s) || r.StartDigest != objectDigest(s) || r.ProcessDigest != objectDigest(p) || !digestID(r.MetadataDigest) || !validRestoreVerificationCheck(c) || c.StartDigest != objectDigest(s) || c.ProcessDigest != objectDigest(p) || c.RootDigest != objectDigest(r) || !validRestoreVerificationResult(c, v) || done.StartDigest != objectDigest(s) || done.ProcessDigest != objectDigest(p) || done.RootDigest != objectDigest(r) || done.CheckDigest != objectDigest(c) || done.VerificationDigest != objectDigest(v) || !digestID(done.SnapshotID) || !digestID(done.SnapshotDigest) || done.TargetIdentity != s.TargetIdentity || !validRestoreTime(done.SourceTime) {
		return done, ErrUncertain
	}
	return done, nil
}
func validRestoreVerificationResult(c restoreVerificationCheck, v restoreVerificationResult) bool {
	return validRestoreVerificationCheck(c) && v.Format == 1 && v.CheckDigest == objectDigest(c) && digestID(v.ContentDigest) && validRestoreTime(v.CheckedAt) && v.VerificationMillis >= 0 && v.VerificationMillis <= int64(7*24*time.Hour/time.Millisecond)
}
func loadRestoreVerification(journal string, s restoreStartRecord, p restoreProcessRecord, r restoreRootRecord) (restoreVerificationCheck, restoreVerificationResult, error) {
	var c restoreVerificationCheck
	var v restoreVerificationResult
	raw, err := readRestoreBundle(filepath.Join(journal, "verify-check"), "restic-restore-verify-check-v1", "check.json")
	if err != nil || decodeRestoreRecord(raw, &c, 8) != nil || !validRestoreVerificationCheck(c) || c.StartDigest != objectDigest(s) || c.ProcessDigest != objectDigest(p) || c.RootDigest != objectDigest(r) {
		return c, v, ErrUncertain
	}
	raw, err = readRestoreBundle(filepath.Join(journal, "verification"), "restic-restore-verification-v1", "result.json")
	if err != nil || decodeRestoreRecord(raw, &v, 5) != nil || !validRestoreVerificationResult(c, v) {
		return c, v, ErrUncertain
	}
	return c, v, nil
}

// CompleteRestore is an internal current-claim outcome owner. It never resolves
// Store jobs itself. Existing complete proofs require another actual data check.
func (a *Adapter) CompleteRestore(ctx context.Context, claim state.Claim, destination restorebinding.Binding, e *RestoreExecution) (state.Outcome, error) {
	return a.completeRestore(ctx, claim, destination, e, false)
}
func (a *Adapter) completeRestore(ctx context.Context, claim state.Claim, destination restorebinding.Binding, e *RestoreExecution, reconciliation bool) (outcome state.Outcome, resultErr error) {
	outcome = state.Outcome{JobID: claim.ID, ExecutionID: claim.ExecutionID, Status: state.Unknown}
	var qualified restoreEvidence
	_, resultErr = a.verifyRestoreContents(ctx, claim, destination, e, restoreVerificationMode{recheck: true, reconciliation: reconciliation, finish: func(op *restoreInspection, catalog *restoreCatalog, point QualifiedRestorePoint, c restoreVerificationCheck, v restoreVerificationResult) error {
		r, err := loadRestoreRoot(filepath.Join(op.journal, "root-metadata"), "restic-restore-root-metadata-v1")
		if err != nil || readRestoreRoot(filepath.Join(op.journal, "root-check"), "restic-restore-root-check-v1", r) != nil || readRestoreStart(filepath.Join(op.journal, "start"), op.start) != nil || readRestoreVerificationCheck(filepath.Join(op.journal, "verify-check"), c) != nil || readRestoreVerificationResult(filepath.Join(op.journal, "verification"), c, v) != nil {
			return ErrUncertain
		}
		process, err := readRestoreProcess(filepath.Join(op.journal, "process"), op.start)
		if err != nil || process != op.process {
			return ErrUncertain
		}
		done := restoreCompletionRecord{1, objectDigest(op.start), objectDigest(process), objectDigest(r), objectDigest(c), objectDigest(v), point.SnapshotID(), point.digest, op.start.TargetIdentity, point.snapshot.Time.UTC(), 0, catalog.ServiceOwner, catalog.ownersChanged(), len(catalog.Special)}
		path := filepath.Join(op.journal, "completion")
		published := false
		if _, err := os.Lstat(path); os.IsNotExist(err) {
			millis, known, err := restoreElapsedMillis(e.began, time.Now())
			if err != nil {
				return err
			}
			if known {
				done.Format = 2
				done.RestoreMillis = millis
			}
			if writeRestoreBundle(path, "restic-restore-completion-v1", "result.json", done) != nil {
				return ErrUncertain
			}
			published = true
		} else if err != nil {
			return ErrUncertain
		}
		raw, err := readRestoreBundle(path, "restic-restore-completion-v1", "result.json")
		if err != nil {
			return ErrUncertain
		}
		actual, err := decodeRestoreCompletion(raw, op.start, process, r, c, v)
		if err != nil || published && actual != done || !a.knownRestoreCompletionUnchanged(op.claim.ExecutionID, actual) {
			return ErrUncertain
		}
		// Rechecks keep the historical receipt and elapsed value exactly. Only
		// the immutable completion facts are recomputed, never its timing.
		comparable := actual
		comparable.Format = 1
		comparable.RestoreMillis = 0
		expected := done
		expected.Format = 1
		expected.RestoreMillis = 0
		if comparable != expected {
			return ErrUncertain
		}
		if _, err := a.config.Store.InspectClaim(op.ctx, op.claim, time.Now().UTC()); err != nil || op.ctx.Err() != nil || destination.Check() != nil {
			return ErrUnavailable
		}
		qualified = restoreEvidence{claim: op.claim, destination: destination, start: op.start, process: process, root: r, check: c, verification: v, completion: &actual}
		outcome = state.Outcome{JobID: op.claim.ID, ExecutionID: op.claim.ExecutionID, Status: state.Committed, Reference: objectDigest(actual), Quiescent: true}
		return nil
	}})
	if resultErr != nil {
		outcome = state.Outcome{JobID: claim.ID, ExecutionID: claim.ExecutionID, Status: state.Unknown}
	} else {
		a.mu.Lock()
		if a.completedRestores == nil {
			a.completedRestores = map[string]restoreEvidence{}
		}
		a.completedRestores[claim.ExecutionID] = qualified
		a.mu.Unlock()
	}
	return outcome, resultErr
}

// A known private publication must not be adopted with changed timing even
// before Store.Resolve has bound its digest. Recovered committed references
// remain independently checked by restoreEvidence's State/reference binding.
func (a *Adapter) knownRestoreCompletionUnchanged(execution string, actual restoreCompletionRecord) bool {
	a.mu.Lock()
	prior, known := a.completedRestores[execution]
	a.mu.Unlock()
	return !known || prior.completion != nil && *prior.completion == actual
}
