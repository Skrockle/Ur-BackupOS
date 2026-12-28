package server

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"ur-backupos/internal/agentbinding"
	"ur-backupos/internal/privatefs"
	native "ur-backupos/internal/restic"
	"ur-backupos/internal/state"
)

// ErrPlanLauncher: this release does not provide the programs that start the
// restores of a plan.
var ErrPlanLauncher = errors.New("the programs for restores are not available")

// RestoreLeft is a restore that had not ended when the state was saved.
type RestoreLeft struct {
	JobID       string `json:"job_id"`
	ExecutionID string `json:"execution_id"`
}

// RebuiltPlan names the restores of the plan that need a decision. None of
// them has a result on this system.
type RebuiltPlan struct {
	PolicyID string `json:"policy_id"`
	// Open restores end with AbandonRestore; until then the plan stays locked.
	Open []RestoreLeft `json:"open"`
	// Waiting restores name the target of the old system and never start.
	Waiting []string `json:"waiting"`
}

const planRebuildKind = "agent-plan-restore-rebuild-v1"

// RebuildPlanRestore creates the four restore directories of an existing plan
// anew on a new system disk, from plan/ and registry/, which stay unchanged.
// The server must be stopped. It refuses as soon as one of the directories
// exists that an interrupted run of this function did not create.
func RebuildPlanRestore(ctx context.Context, cfg Config, policyID string) (RebuiltPlan, error) {
	return rebuildPlanRestore(ctx, cfg, policyID, func(ctx context.Context, c native.Config) error {
		return native.InitializeRebuilt(ctx, c, time.Now())
	}, nativePlanOpener.tools)
}

func rebuildPlanRestore(ctx context.Context, cfg Config, policyID string, initialize func(context.Context, native.Config) error, tools func(AgentPlans, planRecord) error) (RebuiltPlan, error) {
	result := RebuiltPlan{PolicyID: policyID, Open: []RestoreLeft{}, Waiting: []string{}}
	if cfg.AgentPlans == nil {
		return result, errors.New("no agent plans configured")
	}
	if err := validateAgentPlans(cfg); err != nil {
		return result, err
	}
	c := *cfg.AgentPlans
	// state.Open holds the exclusive state lock: a running server refuses it.
	store, err := state.Open(ctx, cfg.StateDir)
	if err != nil {
		return result, errors.New("state unavailable (is the server stopped?)")
	}
	defer store.Close()
	var r planRecord
	records, _ := readAgentPlans(c)
	for _, record := range records {
		if record.PolicyID == policyID {
			r = record
		}
	}
	if r.PolicyID == "" {
		return result, errors.New("plan bundle missing, damaged or in conflict with another plan")
	}
	paths := c.plan(policyID)
	registry, err := agentbinding.Open(paths.registry())
	if err != nil || !matchesPlan(registry, r) || !storedPolicy(store, r) {
		return result, errors.New("plan does not match its registration or the state")
	}
	inventory, err := store.Inventory(ctx)
	if err != nil {
		return result, errors.New("stored jobs unavailable")
	}
	for _, job := range inventory {
		if job.PolicyID != policyID || job.Kind != "restore" {
			continue
		}
		switch job.State {
		case "running", "reconciling":
			result.Open = append(result.Open, RestoreLeft{job.ID, job.ExecutionID})
		case "queued":
			result.Waiting = append(result.Waiting, job.ID)
		}
	}
	directories := []string{paths.destinations(), paths.target(), paths.runtime(), paths.scratch()}
	var present []string
	for _, p := range directories {
		if _, err := os.Lstat(p); err == nil {
			present = append(present, p)
		} else if !os.IsNotExist(err) {
			return result, errors.New("plan directory unreadable")
		}
	}
	started, err := planRebuildStarted(paths, policyID)
	if err != nil {
		return result, err
	}
	if len(present) != 0 && !started {
		return result, errors.New("plan still has restore directories")
	}
	// A new system disk may lack the shared directories; they hold no evidence.
	for _, p := range []string{c.RuntimeDirectory, c.completion(), filepath.Join(c.completion(), "tmp"), filepath.Join(c.RuntimeDirectory, "tools")} {
		if err := os.Mkdir(p, 0o700); err != nil && !os.IsExist(err) {
			return result, errors.New("plan runtime directory not created")
		}
	}
	// The new runtime gets the engine of this release, and only the launcher of
	// this release runs that one. The launcher of the old device may not.
	if r.LauncherSHA256, err = c.launcherDigest(); err != nil || tools(c, r) != nil {
		return result, ErrPlanLauncher
	}
	if native.CheckAgentCompletion(ctx, completionConfig(*c.profile(cfg, r).AgentCompletion, store)) != nil {
		return result, errors.New("storage or vault references rejected")
	}
	if !started {
		data, err := json.Marshal(struct {
			PolicyID string `json:"policy_id"`
			Started  int64  `json:"started"`
		}{policyID, time.Now().UTC().Unix()})
		if err != nil || privatefs.CreateBundle(paths.rebuild(), planRebuildKind, map[string][]byte{"rebuild.json": data}) != nil || privatefs.SyncDirectory(paths.base) != nil {
			return result, errors.New("start not recorded")
		}
	}
	if len(present) != 0 {
		// Left by an interrupted run and never used: the plan stays closed as
		// long as the record of the start exists. Kept, not deleted.
		aside := paths.at("restore-interrupted-" + planStamp())
		if os.Mkdir(aside, 0o700) != nil {
			return result, errors.New("interrupted run not moved aside")
		}
		for _, p := range present {
			if os.Rename(p, filepath.Join(aside, filepath.Base(p))) != nil {
				return result, errors.New("interrupted run not moved aside")
			}
		}
		if privatefs.SyncDirectory(aside) != nil || privatefs.SyncDirectory(paths.base) != nil {
			return result, errors.New("interrupted run not moved aside")
		}
	}
	if os.Mkdir(paths.target(), 0o700) != nil {
		return result, errors.New("restore target not created")
	}
	if err := c.createRestoreDirectories(ctx, cfg, store, nil, r, initialize); err != nil {
		return result, err
	}
	if privatefs.SyncDirectory(paths.base) != nil || os.Rename(paths.rebuild(), paths.at("restore-rebuilt-"+planStamp())) != nil || privatefs.SyncDirectory(paths.base) != nil {
		return result, errors.New("end not recorded; run again")
	}
	return result, nil
}

func planStamp() string { return time.Now().UTC().Format("20060102T150405.000000000") }

// planRebuildStarted reports a confirmed start record of an earlier run. A
// half written one proves nothing and is moved aside.
func planRebuildStarted(paths planPaths, policyID string) (bool, error) {
	if _, err := os.Lstat(paths.rebuild()); os.IsNotExist(err) {
		return false, nil
	}
	files, err := privatefs.ReadBundle(paths.rebuild(), planRebuildKind, []string{"rebuild.json"})
	if err == nil {
		var record struct {
			PolicyID string `json:"policy_id"`
			Started  int64  `json:"started"`
		}
		if json.Unmarshal(files["rebuild.json"], &record) != nil || record.PolicyID != policyID {
			return false, errors.New("start record belongs to another plan")
		}
		return true, nil
	}
	if _, err := os.Lstat(filepath.Join(paths.rebuild(), ".complete")); !os.IsNotExist(err) {
		return false, errors.New("start record damaged")
	}
	if os.Rename(paths.rebuild(), paths.at("restore-interrupted-"+planStamp())) != nil {
		return false, errors.New("interrupted run not moved aside")
	}
	return false, nil
}
