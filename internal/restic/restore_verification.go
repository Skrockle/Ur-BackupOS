package restic

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"time"
	"ur-backupos/internal/restorebinding"
	"ur-backupos/internal/state"
)

// RestoreVerificationObservation is not a state.Outcome or reusable authority.
// Recovery and the shared durable job-completion owner must still qualify it.
type RestoreVerificationObservation struct {
	ExecutionID, ContentDigest, CatalogDigest string
	Entries, Files                            int
	Bytes                                     uint64
	CheckedAt                                 time.Time
	VerificationMillis                        int64
}
type restoreVerificationCheck struct {
	Format        int    `json:"format"`
	StartDigest   string `json:"start_digest"`
	ProcessDigest string `json:"process_digest"`
	RootDigest    string `json:"root_digest"`
	CatalogDigest string `json:"catalog_digest"`
	Entries       int    `json:"entries"`
	Files         int    `json:"files"`
	Bytes         uint64 `json:"bytes"`
}
type restoreVerificationResult struct {
	Format             int       `json:"format"`
	CheckDigest        string    `json:"check_digest"`
	ContentDigest      string    `json:"content_digest"`
	CheckedAt          time.Time `json:"checked_at"`
	VerificationMillis int64     `json:"verification_millis"`
}

func (a *Adapter) VerifyRestoreContents(ctx context.Context, claim state.Claim, destination restorebinding.Binding, e *RestoreExecution) (observation RestoreVerificationObservation, resultErr error) {
	return a.verifyRestoreContents(ctx, claim, destination, e, restoreVerificationMode{})
}

type restoreVerificationMode struct {
	recheck, reconciliation bool
	finish                  func(*restoreInspection, QualifiedRestorePoint, restoreVerificationCheck, restoreVerificationResult) error
}

func (a *Adapter) verifyRestoreContents(ctx context.Context, claim state.Claim, destination restorebinding.Binding, e *RestoreExecution, mode restoreVerificationMode) (observation RestoreVerificationObservation, resultErr error) {
	if e == nil {
		return observation, ErrUnavailable
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	op, release, err := a.openRestoreInspectionMode(ctx, claim, destination, e, mode.reconciliation)
	if err != nil {
		return observation, err
	}
	defer release()
	ctx = op.ctx
	if mode.finish != nil {
		defer func() {
			if resultErr != nil {
				a.fenceRestore(op.claim.ExecutionID)
			}
		}()
	}
	began := time.Now()
	rootRecord, err := loadRestoreRoot(filepath.Join(op.journal, "root-metadata"), "restic-restore-root-metadata-v1")
	if err != nil || rootRecord.StartDigest != objectDigest(op.start) || rootRecord.ProcessDigest != objectDigest(op.process) {
		return observation, ErrUncertain
	}
	var priorCheck restoreVerificationCheck
	var priorResult restoreVerificationResult
	rechecking := false
	for _, name := range []string{"verify-check", "verification"} {
		if _, err := os.Lstat(filepath.Join(op.journal, name)); !os.IsNotExist(err) {
			if !mode.recheck {
				return observation, ErrUncertain
			}
			rechecking = true
		}
	}
	if rechecking {
		priorCheck, priorResult, err = loadRestoreVerification(op.journal, op.start, op.process, rootRecord)
		if err != nil {
			return observation, err
		}
	}
	if mode.finish != nil {
		if _, err := os.Lstat(filepath.Join(op.journal, "completion")); !os.IsNotExist(err) {
			if !rechecking {
				return observation, ErrUncertain
			}
			raw, err := readRestoreBundle(filepath.Join(op.journal, "completion"), "restic-restore-completion-v1", "result.json")
			if err != nil {
				return observation, ErrUncertain
			}
			done, err := decodeRestoreCompletion(raw, op.start, op.process, rootRecord, priorCheck, priorResult)
			if err != nil || done.SnapshotID != e.plan.SnapshotID || done.SnapshotDigest != e.plan.SnapshotDigest {
				return observation, ErrUncertain
			}
		}
	}
	reserved := false
	defer func() {
		if reserved && resultErr != nil {
			a.fenceRestore(op.claim.ExecutionID)
			resultErr = ErrUncertain
		}
	}()
	resultErr = a.withPassword(ctx, op.claim, op.binding, func(password []byte) error {
		point, err := a.qualifyRestoreInspection(op, e, password)
		if err != nil {
			return err
		}
		load := func(kind, selector string) ([]byte, error) {
			if _, err := a.config.Store.InspectClaim(ctx, op.claim, time.Now().UTC()); err != nil || ctx.Err() != nil {
				return nil, ErrUnavailable
			}
			native, err := a.engine.invoke(ctx, op.binding, password, time.Time{}, "cat", kind, selector)
			if !native.Quiet {
				a.fenceRestore(op.claim.ExecutionID)
				return nil, ErrUncertain
			}
			if err != nil {
				return nil, err
			}
			return native.Stdout, nil
		}
		raw, err := load("tree", point.SnapshotID()+":"+filepath.Dir(op.binding.SourcePath))
		if err != nil {
			return err
		}
		nodes, err := parseNativeTree(raw)
		if err != nil {
			return err
		}
		var rootNode nativeTreeNode
		found := false
		for _, node := range nodes {
			if node.Name == filepath.Base(op.binding.SourcePath) {
				rootNode = node
				found = true
			}
		}
		if !found {
			return ErrIdentity
		}
		rootMetadata, err := directoryMetadata(rootNode)
		if err != nil || objectDigest(rootMetadata) != rootRecord.MetadataDigest {
			return ErrIdentity
		}
		catalog, err := buildRestoreCatalog(ctx, rootNode, func(id string) ([]byte, error) { return load("blob", id) })
		if err != nil {
			return err
		}
		catalog, err = selectRestoreCatalog(ctx, catalog, e.plan.Paths)
		if err != nil {
			return err
		}
		check := restoreVerificationCheck{1, objectDigest(op.start), objectDigest(op.process), objectDigest(rootRecord), objectDigest(catalog), len(catalog.Entries), catalog.Files, catalog.Bytes}
		if _, err := a.config.Store.InspectClaim(ctx, op.claim, time.Now().UTC()); err != nil || destination.Check() != nil || ctx.Err() != nil {
			return ErrUnavailable
		}
		if _, err := e.target.Root(); err != nil {
			return ErrIdentity
		}
		reserved = true
		if rechecking {
			if check != priorCheck {
				return ErrIdentity
			}
		} else if writeRestoreBundle(filepath.Join(op.journal, "verify-check"), "restic-restore-verify-check-v1", "check.json", check) != nil || readRestoreVerificationCheck(filepath.Join(op.journal, "verify-check"), check) != nil {
			return ErrUncertain
		}
		targetState, err := inspectRestoreTarget(ctx, op.root, catalog)
		if err != nil {
			return err
		}
		defer clearRestoreTargetScratch(targetState)
		facts, err := compareRestoreSelection(ctx, catalog, e.plan.Paths, func(selector string, consume func(io.Reader) error) error {
			native, err := a.engine.invokeStream(ctx, op.binding, password, consume, "dump", "--archive", "tar", point.SnapshotID()+":"+op.binding.SourcePath, selector)
			if !native.Quiet {
				return ErrUncertain
			}
			return err
		}, func(name string, node nativeTreeNode, data io.Reader) (string, error) {
			return compareRestoreFile(ctx, op.root, name, node, data, targetState)
		})
		if err != nil {
			return err
		}
		if _, err := a.config.Store.InspectClaim(ctx, op.claim, time.Now().UTC()); err != nil || destination.Check() != nil || ctx.Err() != nil {
			return ErrUnavailable
		}
		if err := normalizeRestoreTargetTimes(ctx, op.root, catalog, targetState); err != nil {
			return err
		}
		actual, err := rawSnapshots(op.binding)
		if err != nil || actual[point.SnapshotID()] != point.digest || !nativeLocksAbsent(op.binding) {
			return ErrUncertain
		}
		if _, err := e.target.Root(); err != nil {
			return ErrIdentity
		}
		if _, err := a.config.Store.InspectClaim(ctx, op.claim, time.Now().UTC()); err != nil || destination.Check() != nil || ctx.Err() != nil {
			return ErrUnavailable
		}
		if err := checkRestoreTargetStable(ctx, op.root, catalog, targetState); err != nil {
			return err
		}
		freshPoint, err := a.qualifyRestoreInspection(op, e, password)
		if err != nil || freshPoint.SnapshotID() != point.SnapshotID() || freshPoint.digest != point.digest || !freshPoint.snapshot.Time.Equal(point.snapshot.Time) {
			if err != nil {
				return err
			}
			return ErrIdentity
		}
		result := restoreVerificationResult{1, objectDigest(check), facts.Digest, time.Now().UTC(), time.Since(began).Milliseconds()}
		if rechecking {
			if priorResult.ContentDigest != facts.Digest {
				return ErrIdentity
			}
			result = priorResult
		} else if writeRestoreBundle(filepath.Join(op.journal, "verification"), "restic-restore-verification-v1", "result.json", result) != nil || readRestoreVerificationResult(filepath.Join(op.journal, "verification"), check, result) != nil {
			return ErrUncertain
		}
		if mode.finish != nil {
			if err := mode.finish(op, point, check, result); err != nil {
				return err
			}
			if err := checkRestoreTargetStable(ctx, op.root, catalog, targetState); err != nil {
				return err
			}
		}
		if _, err := e.target.Root(); err != nil {
			return ErrIdentity
		}
		if _, err := a.config.Store.InspectClaim(ctx, op.claim, time.Now().UTC()); err != nil || ctx.Err() != nil || destination.Check() != nil {
			return ErrUnavailable
		}
		observation = RestoreVerificationObservation{op.claim.ExecutionID, result.ContentDigest, check.CatalogDigest, facts.Entries, facts.Files, facts.Bytes, result.CheckedAt, result.VerificationMillis}
		return nil
	})
	return observation, resultErr
}

func validRestoreVerificationCheck(r restoreVerificationCheck) bool {
	return r.Format == 1 && digestID(r.StartDigest) && digestID(r.ProcessDigest) && digestID(r.RootDigest) && digestID(r.CatalogDigest) && r.Entries >= 0 && r.Entries <= maxRestoreEntries && r.Files >= 0 && r.Files <= r.Entries && r.Bytes <= maxRestoreBytes && (r.Files > 0 || r.Bytes == 0)
}
func readRestoreVerificationCheck(path string, expected restoreVerificationCheck) error {
	raw, err := readRestoreBundle(path, "restic-restore-verify-check-v1", "check.json")
	if err != nil {
		return err
	}
	var actual restoreVerificationCheck
	if decodeRestoreRecord(raw, &actual, 8) != nil || !validRestoreVerificationCheck(actual) || actual != expected {
		return ErrUncertain
	}
	return nil
}
func readRestoreVerificationResult(path string, check restoreVerificationCheck, expected restoreVerificationResult) error {
	raw, err := readRestoreBundle(path, "restic-restore-verification-v1", "result.json")
	if err != nil {
		return err
	}
	var actual restoreVerificationResult
	if decodeRestoreRecord(raw, &actual, 5) != nil || !validRestoreVerificationResult(check, actual) || actual != expected {
		return ErrUncertain
	}
	return nil
}
