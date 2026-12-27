package restic

import (
	"context"
	"time"
	"ur-backupos/internal/restorebinding"
	"ur-backupos/internal/state"
)

// QualifiedRestorePoint is a snapshot observation shared by restore and catalog,
// never a reusable start or secret grant.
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
	if err != nil || !ok || a.validateRestoreDestination(destination) != nil || request.PolicyID != current.PolicyID || request.DestinationID != destination.ID() || request.DestinationDigest != destination.Fingerprint() || destination.PolicyID() != b.PolicyID || destination.SourceID() != b.SourceID || destination.RepositoryID() != b.RepositoryID {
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
	pointJob, err := a.restorePointJob(ctx, b, request)
	if err != nil {
		return QualifiedRestorePoint{}, err
	}
	var qualified QualifiedRestorePoint
	err = a.withPassword(ctx, current, b, func(password []byte, creds *s3Credentials) error {
		var err error
		qualified, err = a.qualifyRestoreNative(ctx, b, request, pointJob, password, creds)
		if err != nil {
			return err
		}
		if _, err = a.config.Store.InspectClaim(ctx, current, time.Now().UTC()); err != nil || destination.Check() != nil {
			return ErrUnavailable
		}
		return nil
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

func (a *Adapter) restorePointJob(ctx context.Context, b Binding, request state.RestoreRequest) (state.Claim, error) {
	return a.pointJob(ctx, b, request.PointJobID, request.PointReference)
}
func (a *Adapter) pointJob(ctx context.Context, b Binding, pointID, reference string) (state.Claim, error) {
	inventory, err := a.config.Store.Inventory(ctx)
	if err != nil {
		return state.Claim{}, ErrUnavailable
	}
	for _, job := range inventory {
		if job.ID == pointID && job.Kind == "backup" && job.State == "succeeded" && job.PolicyID == b.PolicyID && job.Reference == reference {
			return job, nil
		}
	}
	return state.Claim{}, ErrUncertain
}
func (a *Adapter) qualifyRestoreNative(ctx context.Context, b Binding, request state.RestoreRequest, job state.Claim, password []byte, creds *s3Credentials) (QualifiedRestorePoint, error) {
	return a.qualifyNativePoint(ctx, b, request.PointReference, job, password, creds)
}
func (a *Adapter) qualifyNativePoint(ctx context.Context, b Binding, reference string, job state.Claim, password []byte, creds *s3Credentials) (QualifiedRestorePoint, error) {
	points, err := a.nativeInventory(ctx, b, password, creds)
	if err != nil {
		return QualifiedRestorePoint{}, err
	}
	for _, point := range points {
		if point.ID == reference {
			digest, err := a.nativePointDigest(ctx, b, job, point, password, creds)
			if err != nil {
				return QualifiedRestorePoint{}, err
			}
			return QualifiedRestorePoint{snapshot: point, jobID: job.ID, digest: digest}, nil
		}
	}
	return QualifiedRestorePoint{}, ErrUncertain
}

// nativePointDigest returns the committed native snapshot identity of one
// point for its point job. An owner-executed local backup proves it through the
// local operation journal (unchanged). A restore-only binding belongs to a
// policy executed by the agent, so no local journal exists: the durable
// evidence is the succeeded job row of exactly this job/execution (committed by
// the independent completion owner) together with the native tags and the raw
// snapshot digest. Both paths bind instance, policy, job, execution, hostname
// and source path; a foreign or ambiguous point is never adopted.
func (a *Adapter) nativePointDigest(ctx context.Context, b Binding, job state.Claim, point Snapshot, password []byte, creds *s3Credentials) (string, error) {
	if job.Kind != "backup" || job.State != "succeeded" || job.PolicyID != b.PolicyID || job.Reference != point.ID {
		return "", ErrUncertain
	}
	if !b.RestoreOnly {
		op, err := readOperation(a.config.RuntimeDirectory, b, a.manifest.Instance, job.ExecutionID)
		if err != nil || !matchesRestorePoint(op, a.manifest.Instance, b, job, point) {
			return "", ErrUncertain
		}
		return op.Result.SnapshotDigest, nil
	}
	raw, err := a.rawDigestsFor(ctx, b, password, creds)
	if err != nil {
		return "", ErrUncertain
	}
	return a.agentPointDigest(b, job, point, raw)
}

// agentPointDigest attributes one point of an agent-executed policy to exactly
// its succeeded job and returns its raw digest.
func (a *Adapter) agentPointDigest(b Binding, job state.Claim, point Snapshot, raw map[string]string) (string, error) {
	if !b.RestoreOnly || job.Kind != "backup" || job.State != "succeeded" || job.PolicyID != b.PolicyID || job.Reference != point.ID {
		return "", ErrUncertain
	}
	instance, policy, id, execution, err := executionFromTags(point.Tags)
	if err != nil || instance != a.manifest.Instance || policy != b.PolicyID || id != job.ID || execution != job.ExecutionID || point.Hostname != b.SourceID || len(point.Paths) != 1 || point.Paths[0] != b.SourcePath || raw[point.ID] == "" {
		return "", ErrUncertain
	}
	return raw[point.ID], nil
}

// restorePointDigest resolves the committed point digest for historical
// re-verification (restart, rejection). The local journal path is unchanged; a
// restore-only binding reads the point again, under its current claim or, for
// the startup inventory of unclaimed executions, under the local owner. A
// missing or foreign point can never be reconstructed from journal alone.
func (a *Adapter) restorePointDigest(ctx context.Context, c state.Claim, b Binding, job state.Claim, request state.RestoreRequest, startup *startupPoints) (string, error) {
	if !b.RestoreOnly {
		op, err := readOperation(a.config.RuntimeDirectory, b, a.manifest.Instance, job.ExecutionID)
		if err != nil || op == nil || op.Result == nil || op.Result.Status != "committed" || op.Result.SnapshotID != request.PointReference || !sameRequest(op.Request, makeRequest(a.manifest.Instance, b, job)) {
			return "", ErrUncertain
		}
		return op.Result.SnapshotDigest, nil
	}
	if c.Token == "" {
		// Startup inventory: a finished or fenced execution holds no claim, so
		// the vault never releases a job secret for it.
		found, err := startup.inventory(ctx, c, b)
		if err != nil {
			return "", err
		}
		for _, point := range found.points {
			if point.ID == request.PointReference {
				return a.agentPointDigest(b, job, point, found.raw)
			}
		}
		return "", ErrUncertain
	}
	var digest string
	err := a.withPassword(ctx, c, b, func(password []byte, creds *s3Credentials) error {
		point, e := a.qualifyNativePoint(ctx, b, request.PointReference, job, password, creds)
		if e != nil {
			return e
		}
		digest = point.digest
		return nil
	})
	return digest, err
}
