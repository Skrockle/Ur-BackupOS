package restic

import (
	"context"
	"io"
	"time"

	"ur-backupos/internal/processwatch"
	"ur-backupos/internal/restorebinding"
	"ur-backupos/internal/state"
)

// observeRestoreClaim shares the existing bounded heartbeat/claim observer.
// It never renews leases. Caller must join it before releasing operation guards.
func (a *Adapter) observeRestoreClaim(ctx context.Context, current state.Claim, destination restorebinding.Binding, reconciliation bool, cancelOperation context.CancelFunc) func() {
	return a.observeReadClaim(ctx, current, destination, reconciliation, "restore", cancelOperation)
}
func (a *Adapter) observeReadClaim(ctx context.Context, current state.Claim, destination restorebinding.Binding, reconciliation bool, kind string, cancelOperation context.CancelFunc) func() {
	observeCtx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		err := processwatch.FeedHeartbeats(observeCtx, io.Discard, current.ExecutionID, current.LeaseUntil, func() (time.Time, error) {
			fresh, err := a.config.Store.InspectClaim(observeCtx, current, time.Now().UTC())
			if err != nil || fresh.Reconciling && !reconciliation || fresh.Kind != kind || fresh.PolicyID != current.PolicyID || fresh.ArchiveTargetID != "" || !fresh.StartBeforeKnown || !fresh.StartBefore.Equal(current.StartBefore) || destination.Check() != nil {
				return time.Time{}, ErrUnavailable
			}
			return fresh.LeaseUntil, nil
		})
		if err != nil && observeCtx.Err() == nil {
			cancelOperation()
		}
		close(done)
	}()
	return func() { stop(); <-done }
}
