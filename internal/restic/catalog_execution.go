package restic

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"ur-backupos/internal/jobs"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/restorebinding"
	"ur-backupos/internal/state"
)

func (a *Adapter) catalogProfile() bool {
	return a.config.CatalogJobs && a.manifest.CatalogJobs && a.config.RestoreTargets && a.manifest.RestoreTargets && a.source != nil
}
func (a *Adapter) catalogDestination(ctx context.Context, c state.Claim) (state.CatalogRequest, restorebinding.Binding, error) {
	r, err := a.config.Store.CatalogRequest(ctx, state.LocalVaultCaller(), c.ID)
	b, ok := a.bindings[c.PolicyID]
	if err != nil || !ok || !a.catalogProfile() || c.Kind != state.CatalogJob || c.ArchiveTargetID != "" || r.PolicyID != c.PolicyID {
		return r, restorebinding.Binding{}, ErrUnavailable
	}
	for _, d := range a.config.RestoreDestinations {
		if d.ID() == r.DestinationID && d.PolicyID() == r.PolicyID && d.Fingerprint() == r.DestinationDigest && d.SourceID() == b.SourceID && d.RepositoryID() == b.RepositoryID && a.validateRestoreDestination(d) == nil {
			return r, d, nil
		}
	}
	return r, restorebinding.Binding{}, ErrIdentity
}
func (a *Adapter) catalogPointBound(ctx context.Context, b Binding, r state.CatalogRequest, p catalogResultRecord) bool {
	return a.catalogPointBoundMode(ctx, b, r, p, true)
}

// The non-quiet variant is restricted to already final private cache reads and
// cache maintenance: it starts no engine and creates no native repository lock.
// Native execution, inspection and recovery still require the quiet wrapper.
func (a *Adapter) catalogPointBoundMode(ctx context.Context, b Binding, r state.CatalogRequest, p catalogResultRecord, quiet bool) bool {
	job, err := a.pointJob(ctx, b, r.PointJobID, r.PointReference)
	if err != nil {
		return false
	}
	op, err := readOperation(a.config.RuntimeDirectory, b, a.manifest.Instance, job.ExecutionID)
	if err != nil || op == nil || op.Result == nil || op.Result.Status != "committed" || !sameRequest(op.Request, makeRequest(a.manifest.Instance, b, job)) || op.Result.SnapshotID != r.PointReference {
		return false
	}
	points, err := rawSnapshots(b)
	return err == nil && verifyConfig(b) == nil && (!quiet || nativeLocksAbsent(b)) && points[r.PointReference] == op.Result.SnapshotDigest && (p.Status != "committed" || p.SnapshotID == r.PointReference && p.SnapshotDigest == op.Result.SnapshotDigest)
}
func (a *Adapter) executeCatalog(ctx context.Context, claim state.Claim) error {
	ctx, leave, err := a.enter(ctx)
	if err != nil {
		return err
	}
	defer leave()
	current, err := a.config.Store.InspectClaim(ctx, claim, time.Now().UTC())
	if err != nil || current.Reconciling || !current.StartBeforeKnown {
		return ErrUnavailable
	}
	intent, destination, err := a.catalogDestination(ctx, current)
	if err != nil {
		return err
	}
	if err := a.SweepExpiredCatalogs(ctx, time.Now().UTC()); err != nil {
		return err
	}
	b := a.bindings[current.PolicyID]
	a.mu.Lock()
	if len(a.uncertain) > 0 {
		a.mu.Unlock()
		return jobs.ErrAdapterFenced
	}
	if !a.recovered || a.closed || len(a.active) > 0 {
		a.mu.Unlock()
		return ErrUncertain
	}
	a.active[current.ExecutionID] = true
	a.mu.Unlock()
	defer func() { a.mu.Lock(); delete(a.active, current.ExecutionID); a.mu.Unlock() }()
	operation, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := a.observeReadClaim(operation, current, destination, false, state.CatalogJob, cancel)
	defer stop()
	if !current.StartBefore.IsZero() && !time.Now().Before(current.StartBefore) {
		return ErrStartWindow
	}
	a.catalogMu.Lock()
	err = a.catalogQuota(1)
	a.catalogMu.Unlock()
	if err != nil {
		return err
	}
	path := catalogPath(a.config.RuntimeDirectory, current.ExecutionID)
	if err := os.Mkdir(path, 0700); err != nil {
		return ErrUncertain
	}
	if privatefs.SyncDirectory(filepath.Dir(path)) != nil {
		return ErrUncertain
	}
	request := a.makeCatalogRequest(b, current, intent)
	if err := writeRestoreBundle(filepath.Join(path, "request"), "restic-catalog-request-v1", "request.json", request); err != nil {
		return err
	}
	var point QualifiedRestorePoint
	var payload []byte
	err = a.withPassword(operation, current, b, func(password []byte, creds *s3Credentials) error {
		job, err := a.pointJob(operation, b, intent.PointJobID, intent.PointReference)
		if err != nil {
			return err
		}
		point, err = a.qualifyNativePoint(operation, b, intent.PointReference, job, password, creds)
		if err != nil {
			return err
		}
		catalog, err := a.loadRestoreCatalog(operation, current, b, point, password, creds, func() bool { return destination.Check() == nil })
		if err != nil {
			return err
		}
		display, err := catalog.directoryDisplay(operation)
		if err != nil {
			return err
		}
		payload, err = encodeDirectoryDisplay(operation, display)
		return err
	})
	if err != nil {
		if errors.Is(err, ErrStartWindow) && operation.Err() == nil && nativeLocksAbsent(b) {
			if _, claimErr := a.config.Store.InspectClaim(operation, current, time.Now().UTC()); claimErr != nil || destination.Check() != nil {
				return ErrUncertain
			}
			deferred := catalogResultRecord{Format: 1, RequestDigest: objectDigest(request), Status: "deferred", Created: time.Now().UTC().Unix(), Quiescent: true}
			if writeErr := writeRestoreBundle(filepath.Join(path, "result"), "restic-catalog-result-v1", "result.json", deferred); writeErr != nil {
				return writeErr
			}
			return err
		}
		a.fenceRestore(current.ExecutionID)
		return jobs.ErrAdapterFenced
	}
	if _, err := a.config.Store.InspectClaim(operation, current, time.Now().UTC()); err != nil || operation.Err() != nil || destination.Check() != nil || !nativeLocksAbsent(b) {
		a.fenceRestore(current.ExecutionID)
		return jobs.ErrAdapterFenced
	}
	a.catalogMu.Lock()
	err = a.catalogQuota(len(payload))
	if err == nil {
		err = privatefs.CreateBoundedBundle(filepath.Join(path, "payload"), "restic-catalog-payload-v1", map[string][]byte{"catalog.json": payload}, maxRestoreMetadata)
	}
	a.catalogMu.Unlock()
	if err != nil {
		return ErrUnavailable
	}
	created := time.Now().UTC().Unix()
	if created < intent.Created.Unix() {
		return ErrUnavailable
	}
	result := catalogResultRecord{Format: 1, RequestDigest: objectDigest(request), Status: "committed", SnapshotID: point.SnapshotID(), SnapshotDigest: point.digest, SnapshotTime: point.snapshot.Time.UTC(), PayloadDigest: catalogBytesDigest(payload), PayloadBytes: len(payload), Created: created, Quiescent: true}
	if _, err := a.config.Store.InspectClaim(operation, current, time.Now().UTC()); err != nil || operation.Err() != nil || destination.Check() != nil || !a.catalogPointBound(operation, b, intent, result) {
		a.fenceRestore(current.ExecutionID)
		return jobs.ErrAdapterFenced
	}
	if err := writeRestoreBundle(filepath.Join(path, "result"), "restic-catalog-result-v1", "result.json", result); err != nil {
		return err
	}
	a.mu.Lock()
	if a.authenticatedCatalogs == nil {
		a.authenticatedCatalogs = map[string]catalogResultRecord{}
	}
	a.authenticatedCatalogs[current.ExecutionID] = result
	a.mu.Unlock()
	return nil
}
func (a *Adapter) inspectCatalog(ctx context.Context, claim state.Claim) (state.Outcome, error) {
	outcome := state.Outcome{JobID: claim.ID, ExecutionID: claim.ExecutionID, Status: state.Unknown}
	ctx, leave, err := a.enter(ctx)
	if err != nil {
		return outcome, err
	}
	defer leave()
	current, err := a.config.Store.InspectClaim(ctx, claim, time.Now().UTC())
	if err != nil {
		return outcome, ErrUnavailable
	}
	intent, destination, err := a.catalogDestination(ctx, current)
	if err != nil {
		return outcome, err
	}
	a.mu.Lock()
	ready := a.recovered && !a.closed && !a.active[current.ExecutionID]
	fenced := len(a.uncertain) > 0
	a.mu.Unlock()
	if fenced {
		return outcome, jobs.ErrAdapterFenced
	}
	if !ready {
		return outcome, ErrUncertain
	}
	a.catalogMu.Lock()
	defer a.catalogMu.Unlock()
	b := a.bindings[current.PolicyID]
	if !a.catalogPointBound(ctx, b, intent, catalogResultRecord{}) || destination.Check() != nil {
		return outcome, a.catalogUncertain(current.ExecutionID)
	}
	path := catalogPath(a.config.RuntimeDirectory, current.ExecutionID)
	if _, err := os.Lstat(path); os.IsNotExist(err) {
		if current.Reference != "" {
			return outcome, a.catalogUncertain(current.ExecutionID)
		}
		outcome.Status = state.Absent
		outcome.Quiescent = true
		outcome.NotStarted = true
		return outcome, nil
	}
	proof, err := readCatalogJournal(ctx, path)
	if err != nil || proof.retired != nil || proof.request != a.makeCatalogRequest(b, current, intent) {
		return outcome, a.catalogUncertain(current.ExecutionID)
	}
	a.mu.Lock()
	published, known := a.authenticatedCatalogs[current.ExecutionID]
	a.mu.Unlock()
	if known && (proof.result == nil || published != *proof.result) {
		return outcome, a.catalogUncertain(current.ExecutionID)
	}
	if proof.result == nil {
		if current.Reference != "" {
			return outcome, a.catalogUncertain(current.ExecutionID)
		}
		r := catalogResultRecord{Format: 1, RequestDigest: objectDigest(proof.request), Status: "absent", Created: time.Now().UTC().Unix(), Quiescent: true}
		if err := writeRestoreBundle(filepath.Join(path, "result"), "restic-catalog-result-v1", "result.json", r); err != nil {
			return outcome, a.catalogUncertain(current.ExecutionID)
		}
		proof.result = &r
	}
	if proof.result.Status == "committed" && current.Reference == "" {
		if err := a.authenticateCatalogResult(ctx, current, b, intent, destination, *proof.result); err != nil {
			return outcome, a.catalogUncertain(current.ExecutionID)
		}
	}
	if !a.catalogPointBound(ctx, b, intent, *proof.result) {
		return outcome, a.catalogUncertain(current.ExecutionID)
	}
	if current.Reference != "" && current.Reference != objectDigest(*proof.result) {
		return outcome, a.catalogUncertain(current.ExecutionID)
	}
	if _, err := a.config.Store.InspectClaim(ctx, current, time.Now().UTC()); err != nil || destination.Check() != nil {
		return outcome, ErrUnavailable
	}
	a.mu.Lock()
	fenced = len(a.uncertain) > 0 || a.closed
	a.mu.Unlock()
	if fenced {
		return outcome, jobs.ErrAdapterFenced
	}
	outcome.Quiescent = true
	if proof.result.Status == "committed" {
		outcome.Status = state.Committed
		outcome.Reference = objectDigest(*proof.result)
	} else {
		outcome.Status = state.Absent
		outcome.NotStarted = proof.result.Status == "deferred"
	}
	return outcome, nil
}

func (a *Adapter) catalogUncertain(execution string) error {
	a.fenceRestore(execution)
	return jobs.ErrAdapterFenced
}
