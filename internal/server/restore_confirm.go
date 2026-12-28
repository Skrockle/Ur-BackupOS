package server

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	native "ur-backupos/internal/restic"
	"ur-backupos/internal/state"
)

// Confirming an aborted restore in the console (docs/architecture/
// 2026-12-27-restore-abandon-button.md). The stopped server of the command is
// replaced by the startup check: it fenced the plan, so nothing runs for it.

var errAbandonClosed = errors.New("restore cannot be closed now")

// abandonable returns the open execution of a restore that the startup check
// of this process fenced. Damage or a slow check never qualify.
func (o *agentPlanOwner) abandonable(ctx context.Context, jobID string) (state.Claim, bool) {
	if o == nil || o.services.router == nil {
		return state.Claim{}, false
	}
	c, ok, err := o.store.JobRecord(ctx, jobID)
	if err != nil || !ok || c.Kind != "restore" || c.State != "reconciling" || c.Reference != "" || c.Token != "" || c.ExecutionID == "" || !o.services.router.Fenced(c.PolicyID) {
		return state.Claim{}, false
	}
	return c, true
}

// abandon closes exactly this execution, sets its files aside and restarts the
// server when it is idle; the next startup check opens the plan. Without the
// file step the restart is requested as well: the start completes it.
func (o *agentPlanOwner) abandon(ctx context.Context, jobID, executionID, actor string) error {
	o.create.Lock()
	defer o.create.Unlock()
	c, ok := o.abandonable(ctx, jobID)
	if !ok {
		// The same confirmation once more, for example after a lost answer.
		c, known, err := o.store.JobRecord(ctx, jobID)
		if err != nil || !known || c.ExecutionID != executionID || !o.confirmed(jobID) {
			return errAbandonClosed
		}
		return nil
	}
	if c.ExecutionID != executionID {
		return errAbandonClosed
	}
	own, err := o.restoreProfile(c.PolicyID)
	if err != nil {
		return errAbandonClosed
	}
	now := time.Now().UTC()
	closed, err := o.store.AbandonRestore(ctx, jobID, executionID, "web:"+actor, now)
	if err != nil {
		return errAbandonClosed
	}
	o.mu.Lock()
	o.closed = append(o.closed, jobID)
	o.mu.Unlock()
	_, err = native.AbandonRestoreFiles(own, jobID, executionID, closed.PolicyID, closed.DestinationID, "web:"+actor, now)
	o.requestRestart()
	return err
}

func (o *agentPlanOwner) confirmed(jobID string) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return contains(o.closed, jobID)
}

func (o *agentPlanOwner) restoreProfile(policy string) (native.Config, error) {
	for _, r := range o.services.records {
		if r.PolicyID == policy {
			return localJobsNativeConfig(o.cfg.AgentPlans.profile(o.cfg, r), o.store, o.witness, nil, false, false)
		}
	}
	return native.Config{}, errAbandonClosed
}

// finishAbandoned completes the file step of restores that the state already
// records as closed, after an interruption between both steps. The startup
// check would take their journal for a contradiction and stop all plans.
func finishAbandoned(ctx context.Context, store *state.Store, c native.Config, policy string) error {
	closed, err := store.AbandonedRestores(ctx, policy)
	if err != nil {
		return err
	}
	for _, a := range closed {
		open, err := abandonOpen(c, a)
		if err != nil {
			return err
		}
		if !open {
			continue
		}
		if _, err := native.AbandonRestoreFiles(c, a.JobID, a.ExecutionID, policy, a.DestinationID, a.Reason, a.Recorded); err != nil {
			return err
		}
	}
	return nil
}

// abandonOpen reports whether something of the execution is still in its place
// or its evidence is missing.
func abandonOpen(c native.Config, a state.AbandonedRestore) (bool, error) {
	exists := func(_ os.FileInfo, err error) (bool, error) {
		if os.IsNotExist(err) {
			return false, nil
		}
		return err == nil, err
	}
	if found, err := exists(os.Lstat(filepath.Join(c.RuntimeDirectory, "restore-target-"+a.ExecutionID))); found || err != nil {
		return found, err
	}
	for _, d := range c.RestoreDestinations {
		if d.ID() != a.DestinationID || d.PolicyID() != a.PolicyID {
			continue
		}
		parent, err := d.OpenParent()
		if err != nil {
			return false, err
		}
		found, err := exists(parent.Lstat("restore-" + a.ExecutionID))
		parent.Close()
		if found || err != nil {
			return found, err
		}
	}
	aside := filepath.Join(c.RuntimeDirectory, "abandoned", a.ExecutionID)
	started, err := exists(os.Lstat(aside))
	if !started || err != nil {
		return false, err
	}
	done, err := exists(os.Lstat(filepath.Join(aside, "abandon.json")))
	return !done, err
}
