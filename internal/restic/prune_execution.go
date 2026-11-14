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
	"ur-backupos/internal/strictjson"
)

func (a *Adapter) pruneProfile() bool {
	return a.config.PruneJobs && a.manifest.PruneJobs
}

func prunePath(runtimeDirectory, execution string) string {
	return filepath.Join(runtimeDirectory, "prune-operations", execution)
}

// maxPruneJournal bounds one prune journal record: the forgotten snapshot set
// of a large target stays well inside it.
const maxPruneJournal = 256 << 10

// The data block garbage collection limits: the free space gate refuses the
// GC on a critically full filesystem, and each pass is bounded so the prune
// never runs into restic's free space deadlock. Vars so the native lab tests
// can exercise the deferred path.
var (
	MinPruneFreeSpace   = uint64(1 << 30) // 1 GiB
	MaxRepackPerPass    = "512M"
	MinRestoreFreeSpace = uint64(1 << 30) // 1 GiB; vars so the native lab tests exercise the refusal path
)

// pruneRepackRecord is the durable data block garbage collection evidence:
// the verified removal of the unreferenced blocks after the forget committed.
type pruneRepackRecord struct {
	Format        int    `json:"format"`
	RequestDigest string `json:"request_digest"`
	Status        string `json:"status"`
	Created       int64  `json:"created"`
	Quiescent     bool   `json:"quiescent"`
}

func writePruneRecord(path, kind, member string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil || len(raw) > maxPruneJournal {
		return ErrUncertain
	}
	if privatefs.CreateBoundedBundle(path, kind, map[string][]byte{member: raw}, maxPruneJournal) != nil {
		return ErrUncertain
	}
	return nil
}

func readPruneRecord(path, kind, member string) ([]byte, error) {
	entries, err := boundedEntries(path, 2)
	if err != nil || len(entries) != 2 {
		return nil, ErrUncertain
	}
	for _, entry := range entries {
		if entry.Name() != member && entry.Name() != ".complete" {
			return nil, ErrUncertain
		}
	}
	files, err := privatefs.ReadBoundedBundle(path, kind, []string{member}, maxPruneJournal)
	if err != nil {
		return nil, ErrUncertain
	}
	return files[member], nil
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
	b, ok := a.bindings[claim.PolicyID]
	if !ok {
		return state.PruneRequest{}, ErrUnavailable
	}
	// The S3 bucket policy is append-only: deletion is denied at the storage
	// layer, so the prune profile never runs against an S3 binding. The
	// rejection comes before any journal or native work.
	if s3Repository(b) {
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
	if err := writePruneRecord(filepath.Join(path, "request"), "restic-prune-request-v1", "request.json", launch); err != nil {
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
	if err := writePruneRecord(filepath.Join(path, "result"), "restic-prune-result-v1", "result.json", result); err != nil {
		return err
	}
	// The data block garbage collection: the forget committed, so the
	// unreferenced blocks are removed and the repository integrity is
	// verified before the execution reports success. The free space gate
	// defers the GC on a critically full filesystem; the job still succeeds
	// because the metadata removal is confirmed and the next prune execution
	// retries the GC.
	if free, err := platformFreeSpace(b.RepositoryPath); err != nil || free < MinPruneFreeSpace {
		deferred := pruneRepackRecord{Format: 1, RequestDigest: objectDigest(launch), Status: "deferred", Created: time.Now().UTC().Unix(), Quiescent: true}
		if writeErr := writePruneRecord(filepath.Join(path, "repack"), "restic-prune-repack-v1", "repack.json", deferred); writeErr != nil {
			return writeErr
		}
		return nil
	}
	err = a.withPassword(ctx, current, b, func(password []byte, creds *s3Credentials) error {
		if _, err := a.engine.invoke(ctx, b, password, creds, time.Time{}, "prune", "--max-unused", "5%", "--max-repack-size", MaxRepackPerPass); err != nil {
			return err
		}
		// The engine invokes with --json: the check reports its summary as
		// JSON with the error count.
		check, err := a.engine.invoke(ctx, b, password, creds, time.Time{}, "check")
		if err != nil {
			return err
		}
		var checkSummary struct {
			NumErrors int `json:"num_errors"`
		}
		if json.Unmarshal(check.Stdout, &checkSummary) != nil || checkSummary.NumErrors != 0 {
			return ErrUncertain
		}
		return nil
	})
	if err != nil {
		a.fenceRestore(current.ExecutionID)
		return jobs.ErrAdapterFenced
	}
	repack := pruneRepackRecord{Format: 1, RequestDigest: objectDigest(launch), Status: "committed", Created: time.Now().UTC().Unix(), Quiescent: true}
	if err := writePruneRecord(filepath.Join(path, "repack"), "restic-prune-repack-v1", "repack.json", repack); err != nil {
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
	raw, err := readPruneRecord(filepath.Join(path, "request"), "restic-prune-request-v1", "request.json")
	if err != nil {
		// A process loss between the directory creation and the launch record
		// leaves the attempt unstarted: the launch record is written before the
		// engine runs. The attempt is published as absent and retried safely
		// under the fresh retention computation.
		if current.Reference != "" {
			a.fenceRestore(current.ExecutionID)
			return outcome, jobs.ErrAdapterFenced
		}
		outcome.Status = state.Absent
		outcome.Quiescent = true
		outcome.NotStarted = true
		return outcome, nil
	}
	var launch pruneRequestRecord
	if strictjson.Decode(raw, &launch) != nil || launch.Format != 1 || launch.JobID != current.ID || launch.PolicyID != current.PolicyID {
		a.fenceRestore(current.ExecutionID)
		return outcome, jobs.ErrAdapterFenced
	}
	raw, err = readPruneRecord(filepath.Join(path, "result"), "restic-prune-result-v1", "result.json")
	if err != nil {
		// A process loss between the launch record and the result record leaves
		// the attempt unconfirmed. The native forget is idempotent under the
		// fresh computation: a safe retry recomputes the verdicts from the
		// current inventory. The missing result is published as absent.
		absent := pruneResultRecord{Format: 1, RequestDigest: objectDigest(launch), Status: "absent", Created: time.Now().UTC().Unix(), Quiescent: true}
		if writeErr := writePruneRecord(filepath.Join(path, "result"), "restic-prune-result-v1", "result.json", absent); writeErr != nil {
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
	if strictjson.Decode(raw, &result) != nil || result.Format != 1 || result.RequestDigest != objectDigest(launch) {
		a.fenceRestore(current.ExecutionID)
		return outcome, jobs.ErrAdapterFenced
	}
	if current.Reference != "" && current.Reference != objectDigest(result) {
		a.fenceRestore(current.ExecutionID)
		return outcome, jobs.ErrAdapterFenced
	}
	raw, err = readPruneRecord(filepath.Join(path, "repack"), "restic-prune-repack-v1", "repack.json")
	if err != nil {
		// The forget committed but the data block garbage collection is
		// unconfirmed: the whole attempt is published as absent and retried
		// safely — the forget is idempotent under the fresh computation and
		// the GC follows in the retry.
		if current.Reference != "" {
			a.fenceRestore(current.ExecutionID)
			return outcome, jobs.ErrAdapterFenced
		}
		outcome.Status = state.Absent
		outcome.Quiescent = true
		return outcome, nil
	}
	var repack pruneRepackRecord
	if strictjson.Decode(raw, &repack) != nil || repack.Format != 1 || repack.RequestDigest != objectDigest(launch) || (repack.Status != "committed" && repack.Status != "deferred") {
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
