package state

import (
	"context"
	"database/sql"
	"errors"
	"time"
	"ur-backupos/internal/access"
	"ur-backupos/internal/agentwire"
)

// CheckAgentStatus checks current identity, policy and protected execution in
// one transaction. It records no progress, advances no sequence and grants no
// dispatch, secret access or completion. A durable dispatch/sequence owner must
// perform those additional checks before a network status endpoint is enabled.
func (s *Store) CheckAgentStatus(ctx context.Context, fingerprint string, data []byte, now time.Time) error {
	rejected := errors.New("agent execution observation rejected")
	report, e := agentwire.DecodeStatus(data)
	if e != nil || !validTime(now) {
		return rejected
	}
	e = s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		return s.checkAgentObservationTx(ctx, tx, fingerprint, report, now)
	})
	if e != nil {
		return rejected
	}
	return nil
}

func (s *Store) checkAgentObservationTx(ctx context.Context, tx *sql.Tx, fingerprint string, report agentwire.Status, now time.Time) error {
	rejected := errors.New("agent execution observation rejected")
	var pending int
	if tx.QueryRowContext(ctx, "SELECT coalesce(max(recovery_pending),0) FROM vault_config").Scan(&pending) != nil || pending != 0 {
		return rejected
	}
	principal, e := authenticateIdentity(ctx, tx, fingerprint, now)
	if e != nil || principal.Role != access.Agent {
		return rejected
	}
	current, e := scanClaim(tx.QueryRowContext(ctx, "SELECT "+claimColumns+" FROM jobs j JOIN job_runs r ON r.job_id=j.id WHERE j.id=?", report.JobID))
	if e != nil || current.State != "running" || current.Kind != "backup" || current.ExecutionID != report.ExecutionID {
		return rejected
	}
	if loadAdmission(ctx, tx, &current) != nil {
		return rejected
	}
	if _, e = s.checkedClaim(ctx, tx, current, now); e != nil {
		return rejected
	}
	var source, repository string
	if tx.QueryRowContext(ctx, "SELECT source_id,target_id FROM policies WHERE id=?", current.PolicyID).Scan(&source, &repository) != nil {
		return rejected
	}
	if !principal.Allows(access.NativeRepository, access.Scope{SourceID: source, RepositoryIDs: []string{repository}}) {
		return rejected
	}
	return nil
}
