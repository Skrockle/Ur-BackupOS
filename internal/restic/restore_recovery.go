package restic

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"ur-backupos/internal/jobs"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/restorebinding"
	"ur-backupos/internal/restoretarget"
	"ur-backupos/internal/state"
)

type restoreEvidence struct {
	claim        state.Claim
	destination  restorebinding.Binding
	start        restoreStartRecord
	process      restoreProcessRecord
	root         restoreRootRecord
	check        restoreVerificationCheck
	verification restoreVerificationResult
	completion   *restoreCompletionRecord
}

func loadRestoreStart(path string) (restoreStartRecord, error) {
	var s restoreStartRecord
	raw, err := readRestoreBundle(path, "restic-restore-start-v1", "start.json")
	if err != nil || decodeRestoreRecord(raw, &s, 10) != nil || !validRestoreStart(s) {
		return s, ErrUncertain
	}
	return s, nil
}
func restoreMembers(journal string, complete bool) bool {
	expected := map[string]bool{".complete": true, "reservation.json": true, "ready": true, "start": true, "process": true, "root-check": true, "root-metadata": true, "verify-check": true, "verification": true}
	if complete {
		expected["completion"] = true
	}
	entries, err := boundedEntries(journal, len(expected))
	if err != nil || len(entries) != len(expected) {
		return false
	}
	for _, entry := range entries {
		if !expected[entry.Name()] || entry.IsDir() != (entry.Name() != ".complete" && entry.Name() != "reservation.json") {
			return false
		}
	}
	return true
}
func (a *Adapter) restoreDestination(ctx context.Context, c state.Claim) (state.RestoreRequest, restorebinding.Binding, error) {
	request, err := a.config.Store.RestoreRequest(ctx, state.LocalVaultCaller(), c.ID)
	if err != nil || c.Kind != "restore" || c.ArchiveTargetID != "" || !a.allowsRestoreSelection(request.Paths) {
		return request, restorebinding.Binding{}, ErrUnavailable
	}
	b, ok := a.bindings[c.PolicyID]
	if !ok {
		return request, restorebinding.Binding{}, ErrIdentity
	}
	for _, d := range a.config.RestoreDestinations {
		if d.ID() == request.DestinationID && d.PolicyID() == c.PolicyID && d.Fingerprint() == request.DestinationDigest && d.SourceID() == b.SourceID && d.RepositoryID() == b.RepositoryID && a.validateRestoreDestination(d) == nil {
			return request, d, nil
		}
	}
	return request, restorebinding.Binding{}, ErrIdentity
}
func (a *Adapter) restoreEvidence(ctx context.Context, c state.Claim) (proof restoreEvidence, e *RestoreExecution, resultErr error) {
	request, destination, err := a.restoreDestination(ctx, c)
	if err != nil || !c.StartBeforeKnown || a.source == nil || !a.config.RestoreTargets || !a.manifest.RestoreTargets {
		return proof, nil, ErrUncertain
	}
	b := a.bindings[c.PolicyID]
	journal := filepath.Join(a.config.RuntimeDirectory, "restore-target-"+c.ExecutionID)
	start, err := loadRestoreStart(filepath.Join(journal, "start"))
	if err != nil || start.Instance != a.manifest.Instance || start.JobID != c.ID || start.PolicyID != c.PolicyID || start.ExecutionID != c.ExecutionID || start.Attempt != c.Attempt || start.IntentDigest != objectDigest(request) || start.DestinationDigest != destination.Fingerprint() {
		return proof, nil, ErrUncertain
	}
	if c.State != "running" && c.State != "reconciling" && c.State != "succeeded" {
		return proof, nil, ErrUncertain
	}
	process, err := readRestoreProcess(filepath.Join(journal, "process"), start)
	if err != nil || process.Error != "" || process.Exit != 0 || !process.Quiescent || !process.Started {
		return proof, nil, ErrUncertain
	}
	root, err := loadRestoreRoot(filepath.Join(journal, "root-metadata"), "restic-restore-root-metadata-v1")
	if err != nil || root.StartDigest != objectDigest(start) || root.ProcessDigest != objectDigest(process) || readRestoreRoot(filepath.Join(journal, "root-check"), "restic-restore-root-check-v1", root) != nil {
		return proof, nil, ErrUncertain
	}
	check, verification, err := loadRestoreVerification(journal, start, process, root)
	if err != nil {
		return proof, nil, err
	}
	pointJob, err := a.restorePointJob(ctx, b, request)
	if err != nil {
		return proof, nil, err
	}
	digest, err := a.restorePointDigest(ctx, c, b, pointJob, request)
	if err != nil {
		return proof, nil, ErrUncertain
	}
	snapshots, err := a.rawDigests(ctx, b)
	if err != nil || verifyConfig(b) != nil || !nativeLocksAbsent(b) || snapshots[request.PointReference] != digest {
		return proof, nil, ErrUncertain
	}
	plan := a.restorePlan(b, c, request, destination, start.TargetIdentity, request.PointReference, digest)
	if restorePlanDigest(plan) != start.PlanDigest {
		return proof, nil, ErrUncertain
	}
	proof = restoreEvidence{claim: c, destination: destination, start: start, process: process, root: root, check: check, verification: verification}
	if _, err := os.Lstat(filepath.Join(journal, "completion")); !os.IsNotExist(err) {
		raw, err := readRestoreBundle(filepath.Join(journal, "completion"), "restic-restore-completion-v1", "result.json")
		if err != nil {
			return proof, nil, ErrUncertain
		}
		done, err := decodeRestoreCompletion(raw, start, process, root, check, verification)
		if err != nil || done.ServiceOwner != plan.ServiceOwner || done.SnapshotID != request.PointReference || done.SnapshotDigest != digest || !a.knownRestoreCompletionUnchanged(c.ExecutionID, done) {
			return proof, nil, ErrUncertain
		}
		proof.completion = &done
	}
	if c.Reference != "" && (proof.completion == nil || c.Reference != objectDigest(*proof.completion)) || c.State == "succeeded" && proof.completion == nil || !restoreMembers(journal, proof.completion != nil) {
		return proof, nil, ErrUncertain
	}
	box, err := restoretarget.Open(journal, destination, restoretarget.Request{JobID: c.ID, PolicyID: c.PolicyID, ExecutionID: c.ExecutionID, Attempt: c.Attempt, IntentDigest: objectDigest(request)})
	if err != nil {
		return proof, nil, ErrUncertain
	}
	defer func() {
		if resultErr != nil {
			box.Close()
		}
	}()
	target, err := box.Root()
	if err != nil {
		return proof, nil, ErrUncertain
	}
	info, err := target.Stat(".")
	if err != nil {
		return proof, nil, ErrUncertain
	}
	identity, err := privatefs.DirectoryIdentity(info)
	if err != nil || identity != start.TargetIdentity {
		return proof, nil, ErrUncertain
	}
	e = &RestoreExecution{owner: a, start: start, plan: plan, target: box, observation: RestoreProcessObservation{ExecutionID: c.ExecutionID, Exit: 0, Started: true, Quiescent: true}}
	return proof, e, nil
}
func (p restoreEvidence) unchanged(journal string) bool {
	if p.completion == nil || !restoreMembers(journal, true) || readRestoreStart(filepath.Join(journal, "start"), p.start) != nil {
		return false
	}
	process, err := readRestoreProcess(filepath.Join(journal, "process"), p.start)
	if err != nil || process != p.process {
		return false
	}
	if readRestoreRoot(filepath.Join(journal, "root-check"), "restic-restore-root-check-v1", p.root) != nil || readRestoreRoot(filepath.Join(journal, "root-metadata"), "restic-restore-root-metadata-v1", p.root) != nil || readRestoreVerificationCheck(filepath.Join(journal, "verify-check"), p.check) != nil || readRestoreVerificationResult(filepath.Join(journal, "verification"), p.check, p.verification) != nil {
		return false
	}
	raw, err := readRestoreBundle(filepath.Join(journal, "completion"), "restic-restore-completion-v1", "result.json")
	if err != nil {
		return false
	}
	actual, err := decodeRestoreCompletion(raw, p.start, p.process, p.root, p.check, p.verification)
	if err != nil || actual != *p.completion {
		return false
	}
	box, err := restoretarget.Open(journal, p.destination, restoretarget.Request{JobID: p.claim.ID, PolicyID: p.claim.PolicyID, ExecutionID: p.claim.ExecutionID, Attempt: p.claim.Attempt, IntentDigest: p.start.IntentDigest})
	if err != nil {
		return false
	}
	defer box.Close()
	identity, err := restoreBoxIdentity(box)
	return err == nil && identity == p.start.TargetIdentity
}
func restoreBoxIdentity(box *restoretarget.Box) (string, error) {
	root, err := box.Root()
	if err != nil {
		return "", ErrUncertain
	}
	info, err := root.Stat(".")
	if err != nil {
		return "", ErrUncertain
	}
	return privatefs.DirectoryIdentity(info)
}
func (a *Adapter) recoverRestoreTargets(ctx context.Context, known map[string]state.Claim) (map[string]restoreEvidence, error) {
	accepted := map[string]restoreEvidence{}
	observed := map[string]string{}
	fenced := false
	entries, err := boundedEntries(a.config.RuntimeDirectory, maxOperations+8)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), "restore-target-") {
			continue
		}
		execution := strings.TrimPrefix(entry.Name(), "restore-target-")
		if ctx.Err() != nil || !entry.IsDir() || !randomID(execution) {
			return nil, ErrUncertain
		}
		start, err := loadRestoreStart(filepath.Join(a.config.RuntimeDirectory, entry.Name(), "start"))
		if err != nil {
			return nil, err
		}
		c, ok := known[start.JobID]
		if !ok || c.ExecutionID != execution {
			return nil, ErrUncertain
		}
		proof, e, err := a.restoreEvidence(ctx, c)
		if err != nil {
			destination, ended := a.endedRestorePrefix(ctx, c)
			if !ended {
				return nil, err
			}
			// Belongs to this runtime and has ended, but has no result. The
			// rest of the inventory still has to be complete.
			observed[execution] = destination.ID()
			fenced = true
			continue
		}
		e.Close()
		observed[execution] = proof.destination.ID()
		if proof.completion != nil {
			accepted[execution] = proof
		}
	}
	// The destination parent is private authority, not an arbitrary record path.
	// Inventory managed box names as well as journals, including stale database
	// recovery which lost an execution's journal entirely. Never adopt an orphan.
	parents := map[string]bool{}
	for _, destination := range a.config.RestoreDestinations {
		if parents[destination.ID()] {
			continue
		}
		parents[destination.ID()] = true
		parent, err := destination.OpenParent()
		if err != nil {
			return nil, ErrUncertain
		}
		file, err := parent.Open(".")
		if err != nil {
			parent.Close()
			return nil, ErrUncertain
		}
		entries, readErr := file.ReadDir(maxOperations + 1)
		file.Close()
		parent.Close()
		if readErr != nil && !errors.Is(readErr, io.EOF) || len(entries) > maxOperations || destination.Check() != nil {
			return nil, ErrUncertain
		}
		for _, entry := range entries {
			if ctx.Err() != nil {
				return nil, ErrUnavailable
			}
			if !strings.HasPrefix(entry.Name(), "restore-") {
				continue
			}
			execution := strings.TrimPrefix(entry.Name(), "restore-")
			if !entry.IsDir() || !randomID(execution) || observed[execution] != destination.ID() {
				return nil, ErrUncertain
			}
		}
	}
	if fenced {
		return nil, jobs.ErrPlanFenced
	}
	return accepted, nil
}

// endedRestorePrefix reports an active execution of this runtime whose process
// has verifiably ended and whose check then stopped. Every record written so
// far must be valid and bound to it, the box must be the reserved one, and
// nothing else may lie in the journal. It is no result and permits no retry.
// Without a receipt of the ended process, or with all records present and yet
// no accepted evidence, the case is a contradiction, not a prefix.
func (a *Adapter) endedRestorePrefix(ctx context.Context, c state.Claim) (restorebinding.Binding, bool) {
	var none restorebinding.Binding
	if c.State != "running" && c.State != "reconciling" {
		return none, false
	}
	request, destination, err := a.restoreDestination(ctx, c)
	if err != nil || c.Reference != "" || !nativeLocksAbsent(a.bindings[c.PolicyID]) {
		return none, false
	}
	journal := filepath.Join(a.config.RuntimeDirectory, "restore-target-"+c.ExecutionID)
	start, err := loadRestoreStart(filepath.Join(journal, "start"))
	if err != nil || start.Instance != a.manifest.Instance || start.JobID != c.ID || start.PolicyID != c.PolicyID || start.ExecutionID != c.ExecutionID || start.Attempt != c.Attempt || start.IntentDigest != objectDigest(request) || start.DestinationDigest != destination.Fingerprint() {
		return none, false
	}
	return destination, endedRestoreJournal(journal, destination, start)
}

func endedRestoreJournal(journal string, destination restorebinding.Binding, start restoreStartRecord) bool {
	process, err := readRestoreProcess(filepath.Join(journal, "process"), start)
	if err != nil || !process.Started || !process.Quiescent {
		return false
	}
	expected := map[string]bool{".complete": true, "reservation.json": true, "ready": true, "start": true, "process": true}
	entries, err := boundedEntries(journal, 8)
	if err != nil {
		return false
	}
	present := map[string]bool{}
	for _, entry := range entries {
		present[entry.Name()] = true
	}
	// The order in which the checks write their records.
	if present["root-check"] {
		expected["root-check"] = true
		root, err := loadRestoreRoot(filepath.Join(journal, "root-check"), "restic-restore-root-check-v1")
		if err != nil || root.StartDigest != objectDigest(start) || root.ProcessDigest != objectDigest(process) {
			return false
		}
		if present["root-metadata"] {
			expected["root-metadata"] = true
			if readRestoreRoot(filepath.Join(journal, "root-metadata"), "restic-restore-root-metadata-v1", root) != nil {
				return false
			}
			if present["verify-check"] {
				expected["verify-check"] = true
				check, err := loadRestoreVerificationCheck(filepath.Join(journal, "verify-check"))
				if err != nil || check.StartDigest != objectDigest(start) || check.ProcessDigest != objectDigest(process) || check.RootDigest != objectDigest(root) {
					return false
				}
			}
		}
	}
	if len(entries) != len(expected) {
		return false
	}
	for _, entry := range entries {
		if !expected[entry.Name()] || entry.IsDir() != (entry.Name() != ".complete" && entry.Name() != "reservation.json") {
			return false
		}
	}
	box, err := restoretarget.Open(journal, destination, restoretarget.Request{JobID: start.JobID, PolicyID: start.PolicyID, ExecutionID: start.ExecutionID, Attempt: start.Attempt, IntentDigest: start.IntentDigest})
	if err != nil {
		return false
	}
	defer box.Close()
	identity, err := restoreBoxIdentity(box)
	return err == nil && identity == start.TargetIdentity
}

func (a *Adapter) inspectRestore(ctx context.Context, claim state.Claim) (outcome state.Outcome, resultErr error) {
	outcome = state.Outcome{JobID: claim.ID, ExecutionID: claim.ExecutionID, Status: state.Unknown}
	ctx, leave, err := a.enter(ctx)
	if err != nil {
		return outcome, err
	}
	defer leave()
	current, err := a.config.Store.InspectClaim(ctx, claim, time.Now().UTC())
	if err != nil {
		return outcome, ErrUnavailable
	}
	a.mu.Lock()
	ready := a.recovered && !a.closed
	busy := a.active[current.ExecutionID]
	fenced := len(a.uncertain) != 0
	a.mu.Unlock()
	if fenced {
		return outcome, jobs.ErrAdapterFenced
	}
	if !ready || busy {
		return outcome, ErrUncertain
	}
	_, _, err = a.restoreDestination(ctx, current)
	if err != nil {
		return outcome, err
	}
	if _, err := os.Lstat(filepath.Join(a.config.RuntimeDirectory, "restore-rejection-"+current.ExecutionID)); !os.IsNotExist(err) {
		outcome, err = a.inspectRestoreRejection(ctx, current)
		if err != nil {
			a.fenceRestore(current.ExecutionID)
			return outcome, jobs.ErrAdapterFenced
		}
		return outcome, nil
	}
	journal := filepath.Join(a.config.RuntimeDirectory, "restore-target-"+current.ExecutionID)
	if _, err := os.Lstat(journal); os.IsNotExist(err) {
		outcome.Status = state.Absent
		outcome.Quiescent = true
		outcome.NotStarted = true
		return outcome, nil
	}
	proof, e, err := a.restoreEvidence(ctx, current)
	if err != nil {
		a.fenceRestore(current.ExecutionID)
		return outcome, atStage("evidence", jobs.ErrAdapterFenced)
	}
	defer e.Close()
	outcome, err = a.completeRestore(ctx, current, proof.destination, e, true)
	if err != nil {
		a.fenceRestore(current.ExecutionID)
		return outcome, atStage("verification", jobs.ErrAdapterFenced)
	}
	return outcome, nil
}
func (a *Adapter) executeRestore(ctx context.Context, c state.Claim) error {
	current, err := a.config.Store.InspectClaim(ctx, c, time.Now().UTC())
	if err != nil || current.Reconciling {
		return ErrUnavailable
	}
	_, destination, err := a.restoreDestination(ctx, current)
	if err != nil {
		return atStage("destination", err)
	}
	e, err := a.ExecuteRestoreProcess(ctx, current, destination)
	if e != nil {
		defer e.Close()
	}
	if err != nil {
		return atStage("process", err)
	}
	if _, err := a.VerifyRestoreRootMetadata(ctx, current, destination, e); err != nil {
		return atStage("root-check", err)
	}
	_, err = a.CompleteRestore(ctx, current, destination, e)
	return atStage("verification", err)
}
