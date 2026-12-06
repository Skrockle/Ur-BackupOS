package server

import (
	"context"
	"errors"
	"time"

	native "ur-backupos/internal/restic"
	"ur-backupos/internal/state"
)

// AbandonResult is the operator-visible outcome of restore-abandon and
// restore-orphan-aside.
type AbandonResult struct {
	State  *state.Abandoned     `json:"state,omitempty"`
	Files  native.AbandonRecord `json:"files"`
	Server string               `json:"server"`
}

func abandonConfig(ctx context.Context, cfg Config) (*state.Store, native.Config, error) {
	if cfg.LocalJobs == nil {
		return nil, native.Config{}, errors.New("restore abandon requires a local job section")
	}
	// state.Open holds the exclusive state lock: a running server refuses it.
	store, err := state.Open(ctx, cfg.StateDir)
	if err != nil {
		return nil, native.Config{}, errors.New("state unavailable (is the server stopped?)")
	}
	nativeConfig, err := localJobsNativeConfig(cfg, store, nil, nil, false, false)
	if err != nil {
		store.Close()
		return nil, native.Config{}, err
	}
	return store, nativeConfig, nil
}

// AbandonRestore closes a restore execution that hangs in reconciliation:
// first the state transition with its audit row, then the journal and the box
// are set aside. A crash between both steps is repaired by running it again.
func AbandonRestore(ctx context.Context, cfg Config, jobID, executionID, reason string) (AbandonResult, error) {
	store, nativeConfig, err := abandonConfig(ctx, cfg)
	if err != nil {
		return AbandonResult{}, err
	}
	defer store.Close()
	now := time.Now().UTC()
	closed, err := store.AbandonRestore(ctx, jobID, executionID, reason, now)
	if err != nil {
		return AbandonResult{}, err
	}
	files, err := native.AbandonRestoreFiles(nativeConfig, jobID, executionID, closed.PolicyID, closed.DestinationID, reason, now)
	if err != nil {
		return AbandonResult{State: &closed, Files: files, Server: "blocked"}, errors.New("state closed but journal/box not set aside; run the command again")
	}
	return AbandonResult{State: &closed, Files: files, Server: "ready-to-start"}, nil
}

// AbandonOrphanRestoreBox sets aside a managed restore box that no job run
// names any more, the startup blocker after manual state repair.
func AbandonOrphanRestoreBox(ctx context.Context, cfg Config, executionID, reason string) (AbandonResult, error) {
	store, nativeConfig, err := abandonConfig(ctx, cfg)
	if err != nil {
		return AbandonResult{}, err
	}
	defer store.Close()
	known, err := store.ExecutionKnown(ctx, executionID)
	if err != nil || known {
		return AbandonResult{}, errors.New("execution is still known to the state; use restore-abandon")
	}
	files, err := native.AbandonOrphanBox(nativeConfig, executionID, reason, time.Now().UTC())
	if err != nil {
		return AbandonResult{Files: files, Server: "blocked"}, err
	}
	return AbandonResult{Files: files, Server: "ready-to-start"}, nil
}
