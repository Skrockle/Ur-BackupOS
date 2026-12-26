package restic

import (
	"context"
	"path/filepath"
	"strings"
	"time"
	"ur-backupos/internal/restorebinding"
	"ur-backupos/internal/restoretarget"
	"ur-backupos/internal/state"
)

// PrepareRestoreTarget is an internal adapter stage, not a public restore API.
// It requalifies the point under the actual claim before creating the exclusive
// target. No process starts and no restore completion is inferred. Unqualified
// target journals fence recovery and new preparation explicitly.
func (a *Adapter) PrepareRestoreTarget(ctx context.Context, claim state.Claim, destination restorebinding.Binding) (*restoretarget.Box, error) {
	if !a.config.RestoreTargets || !a.manifest.RestoreTargets {
		return nil, ErrUnavailable
	}
	ctx, leave, err := a.enter(ctx)
	if err != nil {
		return nil, err
	}
	defer leave()
	if a.validateRestoreDestination(destination) != nil || !a.restoreTargetsAbsent() {
		return nil, ErrUncertain
	}
	// The free space gate refuses a critically full destination before any
	// native work starts; the restore never runs into a mid-transfer ENOSPC
	// when the target is already exhausted. On every refusal existing bytes
	// on the destination and healthy original copies are retained.
	if free, err := destination.FreeSpace(); err != nil || free < MinRestoreFreeSpace {
		return nil, ErrUnavailable
	}
	current, err := a.config.Store.InspectClaim(ctx, claim, time.Now().UTC())
	if err != nil || current.Kind != "restore" || current.Reconciling {
		return nil, ErrUnavailable
	}
	request, err := a.config.Store.RestoreRequest(ctx, state.LocalVaultCaller(), current.ID)
	if err != nil || !a.allowsRestoreSelection(request.Paths) {
		return nil, ErrUnavailable
	}
	if !(len(request.Paths) == 1 && request.Paths[0] == ".") {
		observation, err := a.PreflightRestoreSelection(ctx, current, destination)
		if err != nil {
			return nil, err
		}
		if observation.Rejected {
			return nil, ErrUnavailable
		}
	}
	point, err := a.QualifyRestorePoint(ctx, current, destination)
	if err != nil {
		return nil, err
	}
	if !a.reserveRestoreTarget(claim.ExecutionID) {
		return nil, ErrUncertain
	}
	defer func() { a.mu.Lock(); delete(a.active, claim.ExecutionID); a.mu.Unlock() }()
	current, err = a.config.Store.InspectClaim(ctx, current, time.Now().UTC())
	if err != nil || current.Reconciling || current.Kind != "restore" {
		return nil, ErrUnavailable
	}
	request, err = a.config.Store.RestoreRequest(ctx, state.LocalVaultCaller(), current.ID)
	if err != nil || request.PointReference != point.SnapshotID() || request.PointJobID != point.PointJobID() || request.DestinationDigest != destination.Fingerprint() || destination.Check() != nil {
		return nil, ErrIdentity
	}
	if ctx.Err() != nil {
		return nil, ErrUnavailable
	}
	if !current.StartBefore.IsZero() && !time.Now().Before(current.StartBefore) {
		return nil, ErrStartWindow
	}
	box, err := restoretarget.Prepare(filepath.Join(a.config.RuntimeDirectory, "restore-target-"+current.ExecutionID), destination, restoretarget.Request{JobID: current.ID, PolicyID: current.PolicyID, ExecutionID: current.ExecutionID, Attempt: current.Attempt, IntentDigest: objectDigest(request)})
	if err != nil {
		// Reservation/target mutation may have happened. Do not retry this owner or
		// discard the target merely because this stage returned no capability.
		a.mu.Lock()
		a.uncertain[current.ExecutionID] = true
		a.mu.Unlock()
		return nil, ErrUncertain
	}
	if _, err = a.config.Store.InspectClaim(ctx, current, time.Now().UTC()); err != nil || ctx.Err() != nil || destination.Check() != nil {
		box.Close()
		a.mu.Lock()
		a.uncertain[current.ExecutionID] = true
		a.mu.Unlock()
		return nil, ErrUncertain
	}
	return box, nil
}

// Historical targets pass only after their complete evidence was qualified by
// this owner. Unknown/changed/incomplete prefixes still block new preparation.
func (a *Adapter) restoreTargetsAbsent() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.restoreTargetsReadyLocked()
}
func (a *Adapter) restoreTargetsReadyLocked() bool {
	entries, err := boundedEntries(a.config.RuntimeDirectory, maxOperations+8)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "restore-rejection-") {
			execution := strings.TrimPrefix(entry.Name(), "restore-rejection-")
			proof, ok := a.rejectedRestores[execution]
			if !entry.IsDir() || !randomID(execution) || !ok || !proof.unchanged() {
				return false
			}
		}
		if strings.HasPrefix(entry.Name(), "restore-target-") {
			execution := strings.TrimPrefix(entry.Name(), "restore-target-")
			proof, ok := a.completedRestores[execution]
			if !entry.IsDir() || !randomID(execution) || !ok || proof.completion == nil || !proof.unchanged(filepath.Join(a.config.RuntimeDirectory, entry.Name())) {
				return false
			}
		}
	}
	return true
}

func (a *Adapter) validateRestoreDestination(destination restorebinding.Binding) error {
	if !destination.Valid() {
		return ErrIdentity
	}
	found := false
	for _, pin := range a.manifest.RestoreDestinations {
		if pin.ID == destination.ID() && pin.PolicyID == destination.PolicyID() && pin.Digest == destination.Fingerprint() {
			found = true
			break
		}
	}
	if !found {
		return ErrIdentity
	}
	return validateRestoreDestinationRoots(a.config, destination)
}
func validateRestoreDestinationRoots(c Config, destination restorebinding.Binding) error {
	parent, err := destination.OpenParent()
	if err != nil {
		return ErrIdentity
	}
	defer parent.Close()
	paths := []string{c.Store.Directory(), c.RuntimeDirectory, c.VaultIdentity, c.Binary}
	for _, binding := range c.Bindings {
		// A restore-only binding's SourcePath is the client source path recorded
		// in the native restore prefix; it is not an appliance path and must not
		// take part in the target-root isolation check.
		if !binding.RestoreOnly {
			paths = append(paths, binding.SourcePath)
		}
		if !networkRepository(binding) {
			paths = append(paths, binding.RepositoryPath)
		}
		if binding.SourceProfileDirectory != "" {
			paths = append(paths, binding.SourceProfileDirectory)
		}
	}
	if c.SourceProcess != nil {
		paths = append(paths, c.SourceProcess.Binary, c.SourceProcess.ScratchDirectory)
	}
	for _, path := range paths {
		if path != "" && (contained(parent.Name(), path) || contained(path, parent.Name())) {
			return ErrIdentity
		}
	}
	return nil
}

func (a *Adapter) reserveRestoreTarget(execution string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.recovered || a.closed || len(a.active) != 0 || len(a.uncertain) != 0 || !a.restoreTargetsReadyLocked() {
		return false
	}
	a.active[execution] = true
	return true
}
