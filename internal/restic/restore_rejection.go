package restic

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"ur-backupos/internal/identifiers"
	"ur-backupos/internal/literalpaths"
	"ur-backupos/internal/restorebinding"
	"ur-backupos/internal/state"
)

type restoreRejectionRecord struct {
	Format            int    `json:"format"`
	Instance          string `json:"instance"`
	JobID             string `json:"job_id"`
	PolicyID          string `json:"policy_id"`
	ExecutionID       string `json:"execution_id"`
	Attempt           int    `json:"attempt"`
	IntentDigest      string `json:"intent_digest"`
	DestinationDigest string `json:"destination_digest"`
	SnapshotID        string `json:"snapshot_id"`
	SnapshotDigest    string `json:"snapshot_digest"`
	CatalogDigest     string `json:"catalog_digest"`
	Reason            string `json:"reason"`
}

func decodeRestoreRejection(raw []byte) (restoreRejectionRecord, error) {
	var r restoreRejectionRecord
	if decodeRestoreRecord(raw, &r, 12) != nil || r.Format != 1 || !randomID(r.Instance) || !identifiers.Valid(r.JobID) || !identifiers.Valid(r.PolicyID) || !randomID(r.ExecutionID) || r.Attempt < 1 || r.Attempt > 3 || r.Reason != "selection-not-restorable" {
		return r, ErrUncertain
	}
	for _, v := range []string{r.IntentDigest, r.DestinationDigest, r.SnapshotID, r.SnapshotDigest, r.CatalogDigest} {
		if !digestID(v) {
			return r, ErrUncertain
		}
	}
	return r, nil
}
func loadRestoreRejection(path string) (restoreRejectionRecord, error) {
	raw, err := readRestoreBundle(path, "restic-restore-rejection-v1", "rejection.json")
	if err != nil {
		return restoreRejectionRecord{}, ErrUncertain
	}
	return decodeRestoreRejection(raw)
}
func (a *Adapter) literalRestoreProfile() bool {
	return a.config.RestoreLiteralV2 && a.manifest.RestoreLiteralV2 && a.config.RestoreTargets && a.manifest.RestoreTargets && a.source != nil
}
func (a *Adapter) allowsRestoreSelection(paths []string) bool {
	canonical, err := literalpaths.CanonicalPaths(paths)
	return err == nil && slices.Equal(paths, canonical) && (len(paths) == 1 && paths[0] == "." || a.literalRestoreProfile())
}

type restoreRejectionEvidence struct {
	record      restoreRejectionRecord
	destination restorebinding.Binding
	runtime     string
}

func rejectionAbsent(runtime string, d restorebinding.Binding, execution string) bool {
	if !randomID(execution) || d.Check() != nil {
		return false
	}
	for _, name := range []string{filepath.Join(runtime, "restore-target-"+execution), filepath.Join(runtime, "operations", execution)} {
		if _, err := os.Lstat(name); !os.IsNotExist(err) {
			return false
		}
	}
	parent, err := d.OpenParent()
	if err != nil {
		return false
	}
	defer parent.Close()
	_, err = parent.Lstat("restore-" + execution)
	return os.IsNotExist(err) && d.Check() == nil
}
func (p restoreRejectionEvidence) unchanged() bool {
	r, err := loadRestoreRejection(filepath.Join(p.runtime, "restore-rejection-"+p.record.ExecutionID))
	return err == nil && r == p.record && rejectionAbsent(p.runtime, p.destination, r.ExecutionID)
}

func (a *Adapter) rejectionEvidence(ctx context.Context, c state.Claim, startup *startupPoints) (restoreRejectionEvidence, error) {
	var proof restoreRejectionEvidence
	if !a.literalRestoreProfile() || c.Reference != "" || c.State != "running" && c.State != "reconciling" && c.State != "failed" {
		return proof, ErrUncertain
	}
	request, d, err := a.restoreDestination(ctx, c)
	if err != nil {
		return proof, ErrUncertain
	}
	r, err := loadRestoreRejection(filepath.Join(a.config.RuntimeDirectory, "restore-rejection-"+c.ExecutionID))
	if err != nil || r.Instance != a.manifest.Instance || r.JobID != c.ID || r.PolicyID != c.PolicyID || r.ExecutionID != c.ExecutionID || r.Attempt != c.Attempt || r.IntentDigest != objectDigest(request) || r.DestinationDigest != d.Fingerprint() || r.SnapshotID != request.PointReference || !rejectionAbsent(a.config.RuntimeDirectory, d, c.ExecutionID) {
		return proof, ErrUncertain
	}
	b := a.bindings[c.PolicyID]
	pointJob, err := a.restorePointJob(ctx, b, request)
	if err != nil {
		return proof, ErrUncertain
	}
	digest, err := a.restorePointDigest(ctx, c, b, pointJob, request, startup)
	if err != nil || digest != r.SnapshotDigest {
		return proof, ErrUncertain
	}
	points, err := a.evidenceDigests(ctx, c, b, startup)
	if err != nil || points[r.SnapshotID] != r.SnapshotDigest || verifyConfig(b) != nil || !nativeLocksAbsent(b) {
		return proof, ErrUncertain
	}
	if c.State == "failed" {
		digest, err := a.config.Store.RestoreRejectionDigest(ctx, c)
		if err != nil || digest != objectDigest(r) {
			return proof, ErrUncertain
		}
	}
	return restoreRejectionEvidence{r, d, a.config.RuntimeDirectory}, nil
}

func (a *Adapter) recoverRestoreRejections(ctx context.Context, known map[string]state.Claim, startup *startupPoints) (map[string]restoreRejectionEvidence, error) {
	accepted := map[string]restoreRejectionEvidence{}
	entries, err := boundedEntries(a.config.RuntimeDirectory, maxOperations+8)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), "restore-rejection-") {
			continue
		}
		execution := strings.TrimPrefix(entry.Name(), "restore-rejection-")
		if ctx.Err() != nil || !entry.IsDir() || !randomID(execution) {
			return nil, ErrUncertain
		}
		r, err := loadRestoreRejection(filepath.Join(a.config.RuntimeDirectory, entry.Name()))
		c, ok := known[r.JobID]
		if err != nil || !ok || c.ExecutionID != execution {
			return nil, ErrUncertain
		}
		proof, err := a.rejectionEvidence(ctx, c, startup)
		if err != nil {
			return nil, err
		}
		accepted[execution] = proof
	}
	ledger, err := a.config.Store.RestoreRejectionInventory(ctx)
	if err != nil {
		return nil, err
	}
	lost, err := a.lostRejections()
	if err != nil {
		return nil, err
	}
	for _, e := range ledger {
		if _, owned := a.bindings[e.PolicyID]; !owned {
			continue
		}
		proof, ok := accepted[e.ExecutionID]
		if !ok && lost[e] {
			continue // recorded before this runtime was created anew
		}
		if !ok || proof.record.JobID != e.JobID || objectDigest(proof.record) != e.Digest {
			return nil, ErrUncertain
		}
	}
	return accepted, nil
}

type restoreSelectionOperation struct {
	ctx         context.Context
	claim       state.Claim
	request     state.RestoreRequest
	binding     Binding
	pointJob    state.Claim
	destination restorebinding.Binding
}

func (a *Adapter) openSelectionOperation(ctx context.Context, claim state.Claim, destination restorebinding.Binding, reconciliation bool) (op restoreSelectionOperation, release func(), resultErr error) {
	if !a.literalRestoreProfile() {
		return op, nil, ErrUnavailable
	}
	limited, cancel := context.WithTimeout(ctx, time.Duration(a.source.config.MaximumMillis)*time.Millisecond)
	ctx, leave, err := a.enter(limited)
	if err != nil {
		cancel()
		return op, nil, err
	}
	active := false
	var stop func()
	cleanup := func() {
		if stop != nil {
			stop()
		}
		if active {
			a.mu.Lock()
			delete(a.active, claim.ExecutionID)
			a.mu.Unlock()
		}
		leave()
		cancel()
	}
	defer func() {
		if resultErr != nil {
			cleanup()
		}
	}()
	current, err := a.config.Store.InspectClaim(ctx, claim, time.Now().UTC())
	if err != nil || current.Reconciling && !reconciliation || !current.StartBeforeKnown || current.Reference != "" {
		return op, nil, ErrUnavailable
	}
	request, d, err := a.restoreDestination(ctx, current)
	if err != nil || d.Fingerprint() != destination.Fingerprint() || d.ID() != destination.ID() || destination.Check() != nil {
		return op, nil, ErrIdentity
	}
	a.mu.Lock()
	ready := a.recovered && !a.closed && len(a.active) == 0 && len(a.uncertain) == 0
	if ready && !a.restoreTargetsReadyLocked() {
		a.uncertain[current.ExecutionID] = true
		ready = false
	}
	if ready {
		a.active[current.ExecutionID] = true
		active = true
	}
	a.mu.Unlock()
	if !ready {
		return op, nil, ErrUncertain
	}
	b := a.bindings[current.PolicyID]
	pointJob, err := a.restorePointJob(ctx, b, request)
	if err != nil {
		return op, nil, err
	}
	stop = a.observeRestoreClaim(ctx, current, d, reconciliation, cancel)
	return restoreSelectionOperation{ctx, current, request, b, pointJob, d}, cleanup, nil
}

// RestoreSelectionObservation is not a start grant or a durable job outcome.
type RestoreSelectionObservation struct {
	CatalogDigest, SelectionDigest string
	Rejected                       bool
}

func (a *Adapter) PreflightRestoreSelection(ctx context.Context, claim state.Claim, destination restorebinding.Binding) (observation RestoreSelectionObservation, resultErr error) {
	op, release, err := a.openSelectionOperation(ctx, claim, destination, false)
	if err != nil {
		return observation, err
	}
	defer release()
	journal := filepath.Join(a.config.RuntimeDirectory, "restore-rejection-"+op.claim.ExecutionID)
	if _, err := os.Lstat(journal); !os.IsNotExist(err) {
		return observation, ErrUncertain
	}
	if !rejectionAbsent(a.config.RuntimeDirectory, op.destination, op.claim.ExecutionID) {
		a.fenceRestore(op.claim.ExecutionID)
		return observation, ErrUncertain
	}
	reserved := false
	defer func() {
		if resultErr != nil && (reserved || errors.Is(resultErr, ErrEngine) || errors.Is(resultErr, ErrProtocol) || errors.Is(resultErr, ErrIdentity) || errors.Is(resultErr, ErrUncertain)) {
			a.fenceRestore(op.claim.ExecutionID)
			resultErr = ErrUncertain
		}
	}()
	resultErr = a.withPassword(op.ctx, op.claim, op.binding, func(password []byte, creds *s3Credentials) error {
		point, err := a.qualifyRestoreNative(op.ctx, op.binding, op.request, op.pointJob, password, creds)
		if err != nil {
			return err
		}
		catalog, err := a.loadRestoreCatalog(op.ctx, op.claim, op.binding, point, password, creds, func() bool { return op.destination.Check() == nil })
		if err != nil {
			return err
		}
		observation.CatalogDigest = objectDigest(catalog)
		selected, selectionErr := selectRestoreCatalog(op.ctx, catalog, op.request.Paths)
		if selectionErr == nil {
			observation.SelectionDigest = objectDigest(selected)
			if _, err := a.config.Store.InspectClaim(op.ctx, op.claim, time.Now().UTC()); err != nil || op.ctx.Err() != nil || op.destination.Check() != nil {
				return ErrUnavailable
			}
			return nil
		}
		if !errors.Is(selectionErr, ErrIdentity) {
			return selectionErr
		}
		if !rejectionAbsent(a.config.RuntimeDirectory, op.destination, op.claim.ExecutionID) {
			return ErrUncertain
		}
		if _, err := a.config.Store.InspectClaim(op.ctx, op.claim, time.Now().UTC()); err != nil || op.ctx.Err() != nil {
			return ErrUnavailable
		}
		points, err := a.rawDigestsFor(op.ctx, op.binding, password, creds)
		if err != nil || points[point.SnapshotID()] != point.digest || !nativeLocksAbsent(op.binding) {
			return ErrUncertain
		}
		r := restoreRejectionRecord{1, a.manifest.Instance, op.claim.ID, op.claim.PolicyID, op.claim.ExecutionID, op.claim.Attempt, objectDigest(op.request), op.destination.Fingerprint(), point.SnapshotID(), point.digest, observation.CatalogDigest, "selection-not-restorable"}
		reserved = true
		if writeRestoreBundle(journal, "restic-restore-rejection-v1", "rejection.json", r) != nil {
			return ErrUncertain
		}
		proof, err := a.rejectionEvidence(op.ctx, op.claim, nil)
		if err != nil || proof.record != r || !proof.unchanged() {
			return ErrUncertain
		}
		if _, err := a.config.Store.InspectClaim(op.ctx, op.claim, time.Now().UTC()); err != nil || op.ctx.Err() != nil {
			return ErrUnavailable
		}
		a.mu.Lock()
		if a.rejectedRestores == nil {
			a.rejectedRestores = map[string]restoreRejectionEvidence{}
		}
		a.rejectedRestores[op.claim.ExecutionID] = proof
		a.mu.Unlock()
		observation.Rejected = true
		return nil
	})
	if resultErr != nil {
		return RestoreSelectionObservation{}, resultErr
	}
	return observation, nil
}

func (a *Adapter) inspectRestoreRejection(ctx context.Context, current state.Claim) (outcome state.Outcome, resultErr error) {
	outcome = state.Outcome{JobID: current.ID, ExecutionID: current.ExecutionID, Status: state.Unknown}
	proof, err := a.rejectionEvidence(ctx, current, nil)
	if err != nil {
		return outcome, err
	}
	op, release, err := a.openSelectionOperation(ctx, current, proof.destination, true)
	if err != nil {
		return outcome, err
	}
	defer release()
	resultErr = a.withPassword(op.ctx, op.claim, op.binding, func(password []byte, creds *s3Credentials) error {
		point, err := a.qualifyRestoreNative(op.ctx, op.binding, op.request, op.pointJob, password, creds)
		if err != nil {
			return err
		}
		if point.SnapshotID() != proof.record.SnapshotID || point.digest != proof.record.SnapshotDigest {
			return ErrIdentity
		}
		catalog, err := a.loadRestoreCatalog(op.ctx, op.claim, op.binding, point, password, creds, func() bool { return op.destination.Check() == nil })
		if err != nil {
			return err
		}
		if objectDigest(catalog) != proof.record.CatalogDigest {
			return ErrIdentity
		}
		if _, err := selectRestoreCatalog(op.ctx, catalog, op.request.Paths); !errors.Is(err, ErrIdentity) {
			return ErrIdentity
		}
		fresh, err := a.rejectionEvidence(op.ctx, op.claim, nil)
		if err != nil || fresh.record != proof.record || !proof.unchanged() {
			return ErrUncertain
		}
		if _, err := a.config.Store.InspectClaim(op.ctx, op.claim, time.Now().UTC()); err != nil || op.ctx.Err() != nil {
			return ErrUnavailable
		}
		return nil
	})
	if resultErr != nil {
		return outcome, resultErr
	}
	return state.Outcome{JobID: current.ID, ExecutionID: current.ExecutionID, Status: state.RejectedBeforeStart, Quiescent: true, NotStarted: true, RejectionDigest: objectDigest(proof.record)}, nil
}
