package restic

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"ur-backupos/internal/archives"
	"ur-backupos/internal/jobs"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/state"
)

func (a *Adapter) pruneProfile() bool {
	return a.config.PruneJobs && a.manifest.PruneJobs
}

func prunePath(runtimeDirectory, execution string) string {
	return filepath.Join(runtimeDirectory, "prune-operations", execution)
}

// pruneRequestRecord is the immutable launch record: the retention parameters
// the execution must apply, bound to the job identity before the engine runs.
type pruneRequestRecord struct {
	Format   int    `json:"format"`
	JobID    string `json:"job_id"`
	PolicyID string `json:"policy_id"`
	Window   int64  `json:"window_seconds"`
	KeepLast int    `json:"keep_last"`
	Created  int64  `json:"created"`
}

// pruneResultRecord is the durable execution evidence: the snapshot IDs the
// confirmed native forget removed, bound to the launch record digest.
type pruneResultRecord struct {
	Format        int      `json:"format"`
	RequestDigest string   `json:"request_digest"`
	Status        string   `json:"status"`
	Forgotten     []string `json:"forgotten,omitempty"`
	Created       int64    `json:"created"`
	Quiescent     bool     `json:"quiescent"`
}

func (a *Adapter) pruneJobParameters(ctx context.Context, claim state.Claim) (state.PruneRequest, error) {
	r, err := a.config.Store.PruneRequest(ctx, state.LocalVaultCaller(), claim.ID)
	if err != nil || !a.pruneProfile() || claim.Kind != "prune" || claim.ArchiveTargetID != "" || r.PolicyID != claim.PolicyID {
		return state.PruneRequest{}, ErrUnavailable
	}
	if _, ok := a.bindings[claim.PolicyID]; !ok {
		return state.PruneRequest{}, ErrUnavailable
	}
	return r, nil
}

func (a *Adapter) executePrune(ctx context.Context, claim state.Claim) error {
	ctx, leave, err := a.enter(ctx)
	if err != nil {
		return err
	}
	defer leave()
	current, err := a.config.Store.InspectClaim(ctx, claim, time.Now().UTC())
	if err != nil || current.Reconciling || !current.StartBeforeKnown {
		return ErrUnavailable
	}
	request, err := a.pruneJobParameters(ctx, current)
	if err != nil {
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
	if !current.StartBefore.IsZero() && !time.Now().Before(current.StartBefore) {
		return ErrStartWindow
	}
	path := prunePath(a.config.RuntimeDirectory, current.ExecutionID)
	if err := os.Mkdir(path, 0700); err != nil {
		return ErrUncertain
	}
	if privatefs.SyncDirectory(filepath.Dir(path)) != nil {
		return ErrUncertain
	}
	launch := pruneRequestRecord{Format: 1, JobID: current.ID, PolicyID: request.PolicyID, Window: int64(request.Window / time.Second), KeepLast: request.KeepLast, Created: request.Created.Unix()}
	if err := writeRestoreBundle(filepath.Join(path, "request"), "restic-prune-request-v1", "request.json", launch); err != nil {
		return err
	}
	outcome, err := a.pruneInternal(ctx, current, b, archives.RetentionPolicy{Window: request.Window, KeepLast: request.KeepLast}, time.Now().UTC())
	if err != nil {
		a.fenceRestore(current.ExecutionID)
		return jobs.ErrAdapterFenced
	}
	if _, err := a.config.Store.InspectClaim(ctx, current, time.Now().UTC()); err != nil || !nativeLocksAbsent(b) {
		a.fenceRestore(current.ExecutionID)
		return jobs.ErrAdapterFenced
	}
	result := pruneResultRecord{Format: 1, RequestDigest: objectDigest(launch), Status: "committed", Forgotten: outcome.Forgotten, Created: time.Now().UTC().Unix(), Quiescent: true}
	if err := writeRestoreBundle(filepath.Join(path, "result"), "restic-prune-result-v1", "result.json", result); err != nil {
		return err
	}
	return nil
}

func (a *Adapter) inspectPrune(ctx context.Context, claim state.Claim) (state.Outcome, error) {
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
	if _, err := a.pruneJobParameters(ctx, current); err != nil {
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
	path := prunePath(a.config.RuntimeDirectory, current.ExecutionID)
	if _, err := os.Lstat(path); os.IsNotExist(err) {
		if current.Reference != "" {
			a.fenceRestore(current.ExecutionID)
			return outcome, jobs.ErrAdapterFenced
		}
		outcome.Status = state.Absent
		outcome.Quiescent = true
		outcome.NotStarted = true
		return outcome, nil
	}
	raw, err := readRestoreBundle(filepath.Join(path, "request"), "restic-prune-request-v1", "request.json")
	if err != nil {
		a.fenceRestore(current.ExecutionID)
		return outcome, jobs.ErrAdapterFenced
	}
	var launch pruneRequestRecord
	if json.Unmarshal(raw, &launch) != nil || launch.Format != 1 || launch.JobID != current.ID || launch.PolicyID != current.PolicyID {
		a.fenceRestore(current.ExecutionID)
		return outcome, jobs.ErrAdapterFenced
	}
	raw, err = readRestoreBundle(filepath.Join(path, "result"), "restic-prune-result-v1", "result.json")
	if err != nil {
		// A process loss between the launch record and the result record leaves
		// the attempt unconfirmed. The native forget is idempotent under the
		// fresh computation: a safe retry recomputes the verdicts from the
		// current inventory. The missing result is published as absent.
		absent := pruneResultRecord{Format: 1, RequestDigest: objectDigest(launch), Status: "absent", Created: time.Now().UTC().Unix(), Quiescent: true}
		if writeErr := writeRestoreBundle(filepath.Join(path, "result"), "restic-prune-result-v1", "result.json", absent); writeErr != nil {
			a.fenceRestore(current.ExecutionID)
			return outcome, jobs.ErrAdapterFenced
		}
		if current.Reference != "" {
			a.fenceRestore(current.ExecutionID)
			return outcome, jobs.ErrAdapterFenced
		}
		outcome.Status = state.Absent
		outcome.Quiescent = true
		return outcome, nil
	}
	var result pruneResultRecord
	if json.Unmarshal(raw, &result) != nil || result.Format != 1 || result.RequestDigest != objectDigest(launch) {
		a.fenceRestore(current.ExecutionID)
		return outcome, jobs.ErrAdapterFenced
	}
	if current.Reference != "" && current.Reference != objectDigest(result) {
		a.fenceRestore(current.ExecutionID)
		return outcome, jobs.ErrAdapterFenced
	}
	outcome.Quiescent = true
	if result.Status == "committed" {
		outcome.Status = state.Committed
		outcome.Reference = objectDigest(result)
	} else {
		outcome.Status = state.Absent
		outcome.NotStarted = result.Status == "deferred"
	}
	return outcome, nil
}
