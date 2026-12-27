package state

import (
	"context"
	"database/sql"
	"errors"
	"time"
	"ur-backupos/internal/access"
)

var errDispatch = errors.New("agent dispatch rejected")

// BindAgentDispatch is an internal controller-owner operation. It binds an
// already protected execution to an active enrolled identity, not a wire ID.
// It neither grants a claim nor releases secrets or permits job completion.
func (s *Store) BindAgentDispatch(ctx context.Context, c Claim, identity string, now time.Time) error {
	if !validTime(now) || !validID(identity) {
		return errDispatch
	}
	return s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var pending int
		if tx.QueryRowContext(ctx, "SELECT coalesce(max(recovery_pending),0) FROM vault_config").Scan(&pending) != nil || pending != 0 {
			return errDispatch
		}
		current, e := s.checkedClaim(ctx, tx, c, now)
		if e != nil || current.State != "running" || current.Kind != "backup" {
			return errDispatch
		}
		principal, status, e := identityPrincipal(ctx, tx, identity)
		if e != nil || status != "active" || principal.Role != access.Agent {
			return errDispatch
		}
		var source, repository string
		if tx.QueryRowContext(ctx, "SELECT source_id,target_id FROM policies WHERE id=?", current.PolicyID).Scan(&source, &repository) != nil || !principal.Allows(access.NativeRepository, access.Scope{SourceID: source, RepositoryIDs: []string{repository}}) {
			return errDispatch
		}
		var job, policy, agent, epoch string
		e = tx.QueryRowContext(ctx, "SELECT job_id,policy_id,identity_id,owner_epoch FROM agent_dispatches WHERE execution_id=?", current.ExecutionID).Scan(&job, &policy, &agent, &epoch)
		if e == nil {
			if job == current.ID && policy == current.PolicyID && agent == identity && epoch == current.Epoch {
				return nil
			}
			return errDispatch
		}
		if !errors.Is(e, sql.ErrNoRows) {
			return errDispatch
		}
		var count int
		if tx.QueryRowContext(ctx, "SELECT count(*) FROM agent_dispatches").Scan(&count) != nil || count >= maxJobs {
			return errDispatch
		}
		if _, e = tx.ExecContext(ctx, "INSERT INTO agent_dispatches(execution_id,job_id,policy_id,identity_id,owner_epoch) VALUES(?,?,?,?,?)", current.ExecutionID, current.ID, current.PolicyID, identity, current.Epoch); e != nil {
			return errDispatch
		}
		return nil
	})
}
