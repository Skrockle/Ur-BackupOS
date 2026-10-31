package restic

import (
	"context"
	"time"
	"ur-backupos/internal/restorebinding"
	"ur-backupos/internal/state"
)

// QualifiedRestorePoint is an observation, never a reusable start or secret grant.
// A future executor must qualify again under its current claim and native guards.
type QualifiedRestorePoint struct {
	snapshot      Snapshot
	jobID, digest string
}

func (p QualifiedRestorePoint) SnapshotID() string { return p.snapshot.ID }
func (p QualifiedRestorePoint) PointJobID() string { return p.jobID }

// QualifyRestorePoint reads the native point through the common claim/Vault owner.
// It neither creates a target nor launches or commits a restore operation.
func (a *Adapter) QualifyRestorePoint(ctx context.Context, claim state.Claim, destination restorebinding.Binding) (QualifiedRestorePoint, error) {
	ctx, leave, err := a.enter(ctx)
	if err != nil {
		return QualifiedRestorePoint{}, err
	}
	defer leave()
	current, err := a.config.Store.InspectClaim(ctx, claim, time.Now().UTC())
	if err != nil || current.Kind != "restore" || current.Reconciling || current.ArchiveTargetID != "" {
		return QualifiedRestorePoint{}, ErrUnavailable
	}
	request, err := a.config.Store.RestoreRequest(ctx, state.LocalVaultCaller(), current.ID)
	b, ok := a.bindings[current.PolicyID]
	if err != nil || !ok || !destination.Valid() || destination.Check() != nil || request.PolicyID != current.PolicyID || request.DestinationID != destination.ID() || request.DestinationDigest != destination.Fingerprint() || destination.PolicyID() != b.PolicyID || destination.SourceID() != b.SourceID || destination.RepositoryID() != b.RepositoryID {
		return QualifiedRestorePoint{}, ErrIdentity
	}
	a.mu.Lock()
	ready := a.recovered && !a.closed && len(a.active) == 0 && len(a.uncertain) == 0
	if ready {
		a.active[current.ExecutionID] = true
	}
	a.mu.Unlock()
	if !ready {
		return QualifiedRestorePoint{}, ErrUncertain
	}
	defer func() { a.mu.Lock(); delete(a.active, current.ExecutionID); a.mu.Unlock() }()
	inventory, err := a.config.Store.Inventory(ctx)
	if err != nil {
		return QualifiedRestorePoint{}, ErrUnavailable
	}
	var pointJob state.Claim
	for _, job := range inventory {
		if job.ID == request.PointJobID {
			pointJob = job
		}
	}
	if pointJob.Kind != "backup" || pointJob.State != "succeeded" || pointJob.PolicyID != b.PolicyID || pointJob.Reference != request.PointReference {
		return QualifiedRestorePoint{}, ErrUncertain
	}
	var qualified QualifiedRestorePoint
	err = a.withPassword(ctx, current, b, func(password []byte) error {
		points, e := a.nativeInventory(ctx, b, password)
		if e != nil {
			return e
		}
		for _, point := range points {
			if point.ID != request.PointReference {
				continue
			}
			op, e := readOperation(a.config.RuntimeDirectory, b, a.manifest.Instance, pointJob.ExecutionID)
			if e != nil || !matchesRestorePoint(op, a.manifest.Instance, b, pointJob, point) {
				return ErrUncertain
			}
			if _, e = a.config.Store.InspectClaim(ctx, current, time.Now().UTC()); e != nil || destination.Check() != nil {
				return ErrUnavailable
			}
			qualified = QualifiedRestorePoint{snapshot: point, jobID: pointJob.ID, digest: op.Result.SnapshotDigest}
			return nil
		}
		return ErrUncertain
	})
	if err != nil {
		return QualifiedRestorePoint{}, err
	}
	return qualified, nil
}

func matchesRestorePoint(op *operation, instance string, b Binding, job state.Claim, point Snapshot) bool {
	if op == nil || op.Result == nil || !validResult(op.Request, *op.Result) || op.Result.Status != "committed" || job.Kind != "backup" || job.State != "succeeded" || job.Reference != point.ID || !sameRequest(op.Request, makeRequest(instance, b, job)) || op.Result.SnapshotID != point.ID {
		return false
	}
	owner, policy, id, execution, err := executionFromTags(point.Tags)
	return err == nil && owner == instance && policy == b.PolicyID && id == job.ID && execution == job.ExecutionID && point.Hostname == b.SourceID && len(point.Paths) == 1 && point.Paths[0] == b.SourcePath
}
