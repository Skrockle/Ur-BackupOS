package restic

import (
	"context"
	"time"

	"ur-backupos/internal/jobs"
	"ur-backupos/internal/restorebinding"
	"ur-backupos/internal/state"
)

// An unresolved journal is not its own provenance. Before first Store commit,
// trust only this owner's unchanged authenticated publication or reread the
// complete native catalog under the fresh reconciliation claim.
func (a *Adapter) authenticateCatalogResult(ctx context.Context, current state.Claim, b Binding, intent state.CatalogRequest, destination restorebinding.Binding, result catalogResultRecord) error {
	if result.Created < intent.Created.Unix() || result.Created > time.Now().UTC().Unix() {
		return ErrUncertain
	}
	a.mu.Lock()
	cached, ok := a.authenticatedCatalogs[current.ExecutionID]
	if ok {
		a.mu.Unlock()
		if cached != result {
			return ErrUncertain
		}
		return nil
	}
	if a.closed || !a.recovered || len(a.active) > 0 || len(a.uncertain) > 0 {
		a.mu.Unlock()
		return ErrUncertain
	}
	a.active[current.ExecutionID] = true
	a.mu.Unlock()
	defer func() { a.mu.Lock(); delete(a.active, current.ExecutionID); a.mu.Unlock() }()
	operation, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := a.observeReadClaim(operation, current, destination, true, state.CatalogJob, cancel)
	defer stop()
	err := a.withPasswordBefore(operation, current, b, time.Time{}, func(password []byte, creds *s3Credentials) error {
		job, err := a.pointJob(operation, b, intent.PointJobID, intent.PointReference)
		if err != nil {
			return err
		}
		point, err := a.qualifyNativePoint(operation, b, intent.PointReference, job, password, creds)
		if err != nil {
			return err
		}
		if result.SnapshotID != point.SnapshotID() || result.SnapshotDigest != point.digest || !result.SnapshotTime.Equal(point.snapshot.Time) || result.Created < intent.Created.Unix() || result.Created > time.Now().UTC().Unix() {
			return ErrUncertain
		}
		catalog, err := a.loadRestoreCatalog(operation, current, b, point, password, creds, func() bool { return destination.Check() == nil })
		if err != nil {
			return err
		}
		display, err := catalog.directoryDisplay(operation)
		if err != nil {
			return err
		}
		payload, err := encodeDirectoryDisplay(operation, display)
		if err != nil {
			return err
		}
		if len(payload) != result.PayloadBytes || catalogBytesDigest(payload) != result.PayloadDigest {
			return ErrUncertain
		}
		if _, err := a.config.Store.InspectClaim(operation, current, time.Now().UTC()); err != nil || destination.Check() != nil || !nativeLocksAbsent(b) {
			return ErrUncertain
		}
		return nil
	})
	if err != nil {
		a.fenceRestore(current.ExecutionID)
		return jobs.ErrAdapterFenced
	}
	a.mu.Lock()
	if a.authenticatedCatalogs == nil {
		a.authenticatedCatalogs = map[string]catalogResultRecord{}
	}
	a.authenticatedCatalogs[current.ExecutionID] = result
	a.mu.Unlock()
	return nil
}
