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

// abandonConfigs returns the native profiles that may own the material: the
// local job section or one per plan of the appliance. A damaged plan is left
// out; it cannot name its runtime reliably.
func abandonConfigs(ctx context.Context, cfg Config) (*state.Store, []native.Config, error) {
	if cfg.LocalJobs == nil && cfg.AgentPlans == nil {
		return nil, nil, errors.New("restore abandon requires local jobs or agent plans")
	}
	// state.Open holds the exclusive state lock: a running server refuses it.
	store, err := state.Open(ctx, cfg.StateDir)
	if err != nil {
		return nil, nil, errors.New("state unavailable (is the server stopped?)")
	}
	profiles := []Config{cfg}
	if cfg.AgentPlans != nil {
		profiles = nil
		records, _ := readAgentPlans(*cfg.AgentPlans)
		for _, r := range records {
			profiles = append(profiles, cfg.AgentPlans.profile(cfg, r))
		}
	}
	var configs []native.Config
	for _, profile := range profiles {
		c, profileErr := localJobsNativeConfig(profile, store, nil, nil, false, false)
		if profileErr != nil {
			err = profileErr
			continue
		}
		configs = append(configs, c)
	}
	if len(configs) == 0 {
		store.Close()
		return nil, nil, errors.Join(errors.New("no usable restore profile"), err)
	}
	return store, configs, nil
}

// abandonConfigOf returns the profile of the job's policy, before anything is
// changed.
func abandonConfigOf(ctx context.Context, store *state.Store, configs []native.Config, jobID string) (native.Config, error) {
	inventory, err := store.Inventory(ctx)
	if err != nil {
		return native.Config{}, errors.New("state unavailable")
	}
	for _, claim := range inventory {
		if claim.ID != jobID {
			continue
		}
		for _, c := range configs {
			for _, d := range c.RestoreDestinations {
				if d.PolicyID() == claim.PolicyID {
					return c, nil
				}
			}
		}
	}
	return native.Config{}, errors.New("no restore profile for this job")
}

// AbandonRestore closes a restore execution that hangs in reconciliation:
// first the state transition with its audit row, then the journal and the box
// are set aside. A crash between both steps is repaired by running it again.
func AbandonRestore(ctx context.Context, cfg Config, jobID, executionID, reason string) (AbandonResult, error) {
	store, configs, err := abandonConfigs(ctx, cfg)
	if err != nil {
		return AbandonResult{}, err
	}
	defer store.Close()
	nativeConfig, err := abandonConfigOf(ctx, store, configs, jobID)
	if err != nil {
		return AbandonResult{}, err
	}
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
	store, configs, err := abandonConfigs(ctx, cfg)
	if err != nil {
		return AbandonResult{}, err
	}
	defer store.Close()
	known, err := store.ExecutionKnown(ctx, executionID)
	if err != nil || known {
		return AbandonResult{}, errors.New("execution is still known to the state; use restore-abandon")
	}
	// The execution id is random: at most one profile holds its box.
	var files native.AbandonRecord
	for _, c := range configs {
		if files, err = native.AbandonOrphanBox(c, executionID, reason, time.Now().UTC()); err == nil {
			return AbandonResult{Files: files, Server: "ready-to-start"}, nil
		}
	}
	return AbandonResult{Files: files, Server: "blocked"}, err
}
