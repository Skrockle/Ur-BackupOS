package state

import (
	"context"
	"database/sql"
	"time"
	"ur-backupos/internal/access"
	"ur-backupos/internal/agentwire"
)

// AgentOffers observes only existing dispatches. It never claims or launches
// work, renews a lease, or exports the internal ownership token/epoch.
func (s *Store) AgentOffers(ctx context.Context, fingerprint string, now time.Time) ([]agentwire.Offer, error) {
	if !validTime(now) {
		return nil, errDispatch
	}
	offers := []agentwire.Offer{}
	e := s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var pending int
		if tx.QueryRowContext(ctx, "SELECT coalesce(max(recovery_pending),0) FROM vault_config").Scan(&pending) != nil || pending != 0 {
			return errDispatch
		}
		principal, e := authenticateIdentity(ctx, tx, fingerprint, now)
		if e != nil || principal.Role != access.Agent {
			return errDispatch
		}
		rows, e := tx.QueryContext(ctx, "SELECT "+claimColumns+` FROM jobs j JOIN job_runs r ON r.job_id=j.id JOIN agent_dispatches d ON d.execution_id=r.execution_id AND d.job_id=j.id AND d.policy_id=j.policy_id WHERE d.identity_id=? AND d.owner_epoch=? AND r.state='running' AND r.kind='backup' AND r.lease_until>? ORDER BY j.id LIMIT 8`, principal.ID, s.epoch, now.UnixNano())
		if e != nil {
			return errDispatch
		}
		var claims []Claim
		for rows.Next() {
			c, e := scanClaim(rows)
			if e != nil {
				rows.Close()
				return errDispatch
			}
			claims = append(claims, c)
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return errDispatch
		}
		for _, c := range claims {
			if e = loadAdmission(ctx, tx, &c); e != nil {
				return errDispatch
			}
			if _, e = s.checkedClaim(ctx, tx, c, now); e != nil {
				return errDispatch
			}
			var source, repository string
			if tx.QueryRowContext(ctx, "SELECT source_id,target_id FROM policies WHERE id=?", c.PolicyID).Scan(&source, &repository) != nil || !principal.Allows(access.NativeRepository, access.Scope{SourceID: source, RepositoryIDs: []string{repository}}) {
				return errDispatch
			}
			offers = append(offers, agentwire.Offer{ProtocolVersion: agentwire.OfferVersion, JobID: c.ID, ExecutionID: c.ExecutionID, PolicyID: c.PolicyID, SourceID: source, RepositoryID: repository, Operation: "backup", LeaseUntil: c.LeaseUntil, StartBefore: c.StartBefore})
		}
		return nil
	})
	if e != nil {
		return nil, errDispatch
	}
	return offers, nil
}
