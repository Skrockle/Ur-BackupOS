package restic

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"time"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/processwatch"
	"ur-backupos/internal/restorebinding"
	"ur-backupos/internal/state"
)

type restoreInspection struct {
	ctx             context.Context
	claim, pointJob state.Claim
	request         state.RestoreRequest
	binding         Binding
	start           restoreStartRecord
	process         restoreProcessRecord
	journal         string
	root            *os.Root
	target          *os.File
}

// Caller holds the live execution mutex. Root and content inspections share
// this admission, identity and protected process-evidence owner.
func (a *Adapter) openRestoreInspection(ctx context.Context, claim state.Claim, destination restorebinding.Binding, e *RestoreExecution) (op *restoreInspection, release func(), resultErr error) {
	return a.openRestoreInspectionMode(ctx, claim, destination, e, false)
}
func (a *Adapter) openRestoreInspectionMode(ctx context.Context, claim state.Claim, destination restorebinding.Binding, e *RestoreExecution, reconciliation bool) (op *restoreInspection, release func(), resultErr error) {
	if e == nil || a.source == nil || !a.config.RestoreTargets || !a.manifest.RestoreTargets || e.owner != a || e.target == nil || !validRestoreStart(e.start) || e.observation.Error != "" || !e.observation.Started || !e.observation.Quiescent || e.observation.Exit != 0 {
		return nil, nil, ErrUnavailable
	}
	limited, cancelLimit := context.WithTimeout(ctx, time.Duration(a.source.config.MaximumMillis)*time.Millisecond)
	ctx, leave, err := a.enter(limited)
	if err != nil {
		cancelLimit()
		return nil, nil, err
	}
	active := false
	var target *os.File
	var stopObservation context.CancelFunc
	var observationDone chan struct{}
	cleanup := func() {
		if stopObservation != nil {
			stopObservation()
			<-observationDone
		}
		if target != nil {
			target.Close()
		}
		if active {
			a.mu.Lock()
			delete(a.active, claim.ExecutionID)
			a.mu.Unlock()
		}
		leave()
		cancelLimit()
	}
	defer func() {
		if resultErr != nil {
			cleanup()
		}
	}()
	current, err := a.config.Store.InspectClaim(ctx, claim, time.Now().UTC())
	start := e.start
	if err != nil || current.Kind != "restore" || current.Reconciling && !reconciliation || current.ArchiveTargetID != "" || current.ID != start.JobID || current.PolicyID != start.PolicyID || current.ExecutionID != start.ExecutionID || current.Attempt != start.Attempt {
		return nil, nil, ErrUnavailable
	}
	request, err := a.config.Store.RestoreRequest(ctx, state.LocalVaultCaller(), current.ID)
	b, ok := a.bindings[current.PolicyID]
	if err != nil || !ok || objectDigest(request) != start.IntentDigest || a.validateRestoreDestination(destination) != nil || request.DestinationID != destination.ID() || request.DestinationDigest != destination.Fingerprint() || destination.Fingerprint() != start.DestinationDigest || destination.PolicyID() != b.PolicyID || destination.SourceID() != b.SourceID || destination.RepositoryID() != b.RepositoryID || filepath.Dir(b.SourcePath) == b.SourcePath {
		return nil, nil, ErrIdentity
	}
	a.mu.Lock()
	ready := a.recovered && !a.closed && len(a.active) == 0 && len(a.uncertain) == 0
	if ready {
		a.active[current.ExecutionID] = true
		active = true
	}
	a.mu.Unlock()
	if !ready {
		return nil, nil, ErrUncertain
	}
	journal := filepath.Join(a.config.RuntimeDirectory, "restore-target-"+current.ExecutionID)
	if readRestoreStart(filepath.Join(journal, "start"), start) != nil {
		return nil, nil, ErrUncertain
	}
	process, err := readRestoreProcess(filepath.Join(journal, "process"), start)
	if err != nil || process.Error != "" || !process.Quiescent || !process.Started || process.Exit != 0 {
		return nil, nil, ErrUncertain
	}
	root, err := e.target.Root()
	if err != nil {
		return nil, nil, ErrIdentity
	}
	target, err = root.Open(".")
	if err != nil {
		return nil, nil, ErrIdentity
	}
	info, err := target.Stat()
	if err != nil {
		return nil, nil, ErrIdentity
	}
	identity, err := privatefs.DirectoryIdentity(info)
	if err != nil || identity != start.TargetIdentity {
		return nil, nil, ErrIdentity
	}
	pointJob, err := a.restorePointJob(ctx, b, request)
	if err != nil {
		return nil, nil, err
	}
	observeCtx, stop := context.WithCancel(ctx)
	stopObservation = stop
	observationDone = make(chan struct{})
	go func() {
		err := processwatch.FeedHeartbeats(observeCtx, io.Discard, current.ExecutionID, current.LeaseUntil, func() (time.Time, error) {
			fresh, err := a.config.Store.InspectClaim(observeCtx, current, time.Now().UTC())
			if err != nil || fresh.Reconciling && !reconciliation || fresh.Kind != "restore" || fresh.PolicyID != current.PolicyID || fresh.ArchiveTargetID != "" || !fresh.StartBeforeKnown || !fresh.StartBefore.Equal(current.StartBefore) || destination.Check() != nil {
				return time.Time{}, ErrUnavailable
			}
			return fresh.LeaseUntil, nil
		})
		if err != nil && observeCtx.Err() == nil {
			cancelLimit()
		}
		close(observationDone)
	}()
	return &restoreInspection{ctx, current, pointJob, request, b, start, process, journal, root, target}, cleanup, nil
}

func (a *Adapter) qualifyRestoreInspection(op *restoreInspection, e *RestoreExecution, password []byte) (QualifiedRestorePoint, error) {
	point, err := a.qualifyRestoreNative(op.ctx, op.binding, op.request, op.pointJob, password)
	if err != nil {
		return point, err
	}
	if point.SnapshotID() != e.plan.SnapshotID || point.digest != e.plan.SnapshotDigest || restorePlanDigest(e.plan) != op.start.PlanDigest {
		return QualifiedRestorePoint{}, ErrIdentity
	}
	return point, nil
}
