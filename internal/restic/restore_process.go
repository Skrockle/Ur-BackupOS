package restic

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"
	"ur-backupos/internal/agentwire"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/restorebinding"
	"ur-backupos/internal/restoretarget"
	"ur-backupos/internal/sourceexec"
	"ur-backupos/internal/state"
)

// RestoreProcessObservation is process fact, never a state.Outcome or job commit.
type RestoreProcessObservation struct {
	ExecutionID        string
	Exit               int
	Started, Quiescent bool
	Error              string
}
type RestoreExecution struct {
	began       time.Time
	mu          sync.Mutex
	owner       *Adapter
	start       restoreStartRecord
	plan        sourceexec.RestorePlan
	target      *restoretarget.Box
	observation RestoreProcessObservation
}

func (e *RestoreExecution) Process() RestoreProcessObservation {
	if e == nil {
		return RestoreProcessObservation{Exit: -1, Error: "unavailable"}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.observation
}
func (e *RestoreExecution) Target() (*os.Root, error) {
	if e == nil {
		return nil, ErrUnavailable
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.target == nil || !e.observation.Quiescent {
		return nil, ErrUnavailable
	}
	return e.target.Root()
}
func (e *RestoreExecution) Close() error {
	if e == nil {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.target.Close()
}
func (a *Adapter) fenceRestore(execution string) {
	a.mu.Lock()
	a.uncertain[execution] = true
	a.mu.Unlock()
}
func restoreErrorClass(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrUncertain):
		return "uncertain"
	case errors.Is(err, ErrProtocol):
		return "protocol"
	case errors.Is(err, ErrIdentity):
		return "identity"
	case errors.Is(err, ErrStartWindow):
		return "start-window"
	case errors.Is(err, ErrEngine):
		return "engine"
	default:
		return "unavailable"
	}
}

// ExecuteRestoreProcess connects the actual current claim/Vault/point/target
// owners to the pinned process. It never marks the restore job successful.
// Caller owns lease renewal and must close the returned inspection handle even
// on error. Process-only journals fence restart; only the independent bound
// completion/recovery owner may qualify a verified historical target.
func (a *Adapter) ExecuteRestoreProcess(ctx context.Context, claim state.Claim, destination restorebinding.Binding) (execution *RestoreExecution, resultErr error) {
	began := time.Now()
	if !a.config.RestoreTargets || !a.manifest.RestoreTargets || a.source == nil {
		return nil, ErrUnavailable
	}
	ctx, leave, err := a.enter(ctx)
	if err != nil {
		return nil, err
	}
	defer leave()
	current, err := a.config.Store.InspectClaim(ctx, claim, time.Now().UTC())
	if err != nil || current.Kind != "restore" || current.Reconciling {
		return nil, ErrUnavailable
	}
	request, err := a.config.Store.RestoreRequest(ctx, state.LocalVaultCaller(), current.ID)
	if err != nil || !a.allowsRestoreSelection(request.Paths) {
		return nil, ErrUnavailable
	}
	box, err := a.PrepareRestoreTarget(ctx, current, destination)
	if err != nil {
		return nil, err
	}
	execution = &RestoreExecution{began: began, owner: a, target: box, observation: RestoreProcessObservation{ExecutionID: current.ExecutionID, Exit: -1, Error: "uncertain"}}
	recorded := false
	defer func() {
		if !recorded {
			a.fenceRestore(current.ExecutionID)
			resultErr = ErrUncertain
		}
	}()
	a.mu.Lock()
	ready := a.recovered && !a.closed && len(a.active) == 0 && len(a.uncertain) == 0
	if ready {
		a.active[current.ExecutionID] = true
	}
	a.mu.Unlock()
	if !ready {
		return execution, ErrUncertain
	}
	defer func() { a.mu.Lock(); delete(a.active, current.ExecutionID); a.mu.Unlock() }()
	b, ok := a.bindings[current.PolicyID]
	if !ok {
		return execution, ErrUnavailable
	}
	pointJob, err := a.restorePointJob(ctx, b, request)
	if err != nil {
		return execution, err
	}
	resultErr = a.withPassword(ctx, current, b, func(password []byte, creds *s3Credentials) error {
		point, err := a.qualifyRestoreNative(ctx, b, request, pointJob, password, creds)
		if err != nil {
			return err
		}
		fresh, err := a.config.Store.InspectClaim(ctx, current, time.Now().UTC())
		if err != nil || destination.Check() != nil || box.CheckFresh() != nil || ctx.Err() != nil {
			return ErrUnavailable
		}
		current = fresh
		root, err := box.Root()
		if err != nil {
			return ErrIdentity
		}
		info, err := root.Stat(".")
		if err != nil {
			return ErrIdentity
		}
		targetIdentity, err := privatefs.DirectoryIdentity(info)
		if err != nil {
			return ErrIdentity
		}
		plan := a.restorePlan(b, current, request, destination, targetIdentity, point.SnapshotID(), point.digest)
		raw, err := json.Marshal(plan)
		if err != nil {
			return ErrProtocol
		}
		if _, err = sourceexec.DecodeRestorePlan(raw, time.Now().UTC()); err != nil {
			return ErrUnavailable
		}
		start := restoreStartRecord{Format: 1, Instance: a.manifest.Instance, JobID: current.ID, PolicyID: current.PolicyID, ExecutionID: current.ExecutionID, Attempt: current.Attempt, IntentDigest: objectDigest(request), DestinationDigest: destination.Fingerprint(), TargetIdentity: targetIdentity, PlanDigest: restorePlanDigest(plan)}
		journal := filepath.Join(a.config.RuntimeDirectory, "restore-target-"+current.ExecutionID)
		if !validRestoreStart(start) || writeRestoreBundle(filepath.Join(journal, "start"), "restic-restore-start-v1", "start.json", start) != nil || readRestoreStart(filepath.Join(journal, "start"), start) != nil {
			return ErrUncertain
		}
		execution.start, execution.plan = start, plan
		target, err := box.TakeFresh()
		if err != nil {
			return ErrIdentity
		}
		defer target.Close()
		native, runErr := a.source.invokeOwned(ctx, a.engine, a.config.Store, b, current, password, target, ownedLaunch{restore: &plan, creds: creds})
		if !native.Quiet {
			runErr = ErrUncertain
		}
		if runErr == nil {
			actual, err := a.rawDigestsFor(ctx, b, password, creds)
			if err != nil || actual[point.SnapshotID()] != point.digest || !nativeLocksAbsent(b) {
				runErr = ErrUncertain
			}
			if _, err := a.config.Store.InspectClaim(ctx, current, time.Now().UTC()); (err != nil || destination.Check() != nil || ctx.Err() != nil) && runErr == nil {
				runErr = ErrUnavailable
			}
		}
		result := restoreProcessRecord{Format: 1, StartDigest: objectDigest(start), Exit: native.Exit, Started: native.Started, Quiescent: native.Quiet, Error: restoreErrorClass(runErr)}
		if writeRestoreBundle(filepath.Join(journal, "process"), "restic-restore-process-v1", "process.json", result) != nil {
			return ErrUncertain
		}
		confirmed, err := readRestoreProcess(filepath.Join(journal, "process"), start)
		if err != nil {
			return ErrUncertain
		}
		recorded = true
		execution.observation = RestoreProcessObservation{ExecutionID: current.ExecutionID, Exit: confirmed.Exit, Started: confirmed.Started, Quiescent: confirmed.Quiescent, Error: confirmed.Error}
		if !native.Quiet || errors.Is(runErr, ErrUncertain) {
			a.fenceRestore(current.ExecutionID)
		}
		return runErr
	})
	return execution, resultErr
}

func (a *Adapter) restorePlan(b Binding, c state.Claim, request state.RestoreRequest, destination restorebinding.Binding, targetIdentity, snapshot, digest string) sourceexec.RestorePlan {
	format := 1
	if a.literalRestoreProfile() && !(len(request.Paths) == 1 && request.Paths[0] == ".") {
		format = 2
	}
	return sourceexec.RestorePlan{Format: format, Instance: a.manifest.Instance, Offer: agentwire.Offer{ProtocolVersion: agentwire.OfferVersion, JobID: c.ID, ExecutionID: c.ExecutionID, PolicyID: c.PolicyID, SourceID: b.SourceID, RepositoryID: b.RepositoryID, Operation: "restore", LeaseUntil: c.LeaseUntil, StartBefore: c.StartBefore}, DestinationID: destination.ID(), DestinationDigest: destination.Fingerprint(), TargetIdentity: targetIdentity, IntentDigest: objectDigest(request), NativeConfigSHA256: b.NativeConfigSHA256, SnapshotID: snapshot, SnapshotDigest: digest, SourceRoot: b.SourcePath, Paths: append([]string(nil), request.Paths...), MaximumMillis: a.source.config.MaximumMillis, Channel: s3Repository(b), ServiceOwner: b.ServiceOwner}
}
