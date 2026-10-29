package state

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// RenewClaim is an internal ownership heartbeat. It never creates an execution,
// revives a lost lease, changes the token/epoch, or releases a resource lock.
func (s *Store) RenewClaim(ctx context.Context, c Claim, now time.Time, lease time.Duration) (time.Time, error) {
	if !validTime(now) || lease < time.Second || lease > 10*time.Minute || !validTime(now.Add(lease)) {
		return time.Time{}, errors.New("invalid renewal limits")
	}
	var until time.Time
	err := s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var pending int
		if err := tx.QueryRowContext(ctx, "SELECT coalesce(max(recovery_pending),0) FROM vault_config").Scan(&pending); err != nil || pending != 0 {
			return errors.New("recovery blocks claim renewal")
		}
		current, err := s.checkedClaim(ctx, tx, c, now)
		if err != nil {
			return err
		}
		if !validTime(current.LeaseUntil) {
			return errors.New("invalid current claim deadline")
		}
		until = now.Add(lease).UTC()
		if until.Before(current.LeaseUntil) {
			until = current.LeaseUntil
		}
		_, err = tx.ExecContext(ctx, "UPDATE job_runs SET lease_until=? WHERE job_id=?", until.UnixNano(), current.ID)
		return err
	})
	if err != nil {
		return time.Time{}, err
	}
	return until, nil
}

// InspectClaim returns the current authoritative operation binding for internal
// adapters. A caller-supplied Kind or PolicyID is not an authorization source.
func (s *Store) InspectClaim(ctx context.Context, c Claim, now time.Time) (Claim, error) {
	if !validTime(now) {
		return Claim{}, errors.New("invalid inspection clock")
	}
	var out Claim
	err := s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var e error
		out, e = s.checkedClaim(ctx, tx, c, now)
		return e
	})
	return out, err
}
