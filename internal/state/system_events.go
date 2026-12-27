package state

import (
	"context"
	"database/sql"
	"time"

	"ur-backupos/internal/access"
)

// systemReportAge bounds how long after the fact an outcome is still recorded.
const systemReportAge = 15 * time.Minute

// SystemChange names a change to the system itself. Subject says what happens
// ("network-apply"), Detail to what ("static-192-168-1-20-24"); both are
// identifiers, never free text.
type SystemChange struct {
	Subject, Detail string
}

func (c SystemChange) valid() bool {
	return validID(c.Subject) && (c.Detail == "" || validID(c.Detail))
}

// RequestSystemChange records who asks for a change before the request leaves
// the server. Without the record there is no change. A caller without the
// right leaves a refused event. One event stays free for the outcome.
func (s *Store) RequestSystemChange(ctx context.Context, c VaultCaller, change SystemChange) error {
	if c.job != nil || !change.valid() {
		return errVault
	}
	allowed := false
	err := s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := systemEventsOpen(ctx, tx, 2); err != nil {
			return err
		}
		now := time.Now().UTC()
		p, err := vaultActor(ctx, tx, c, now)
		if err != nil {
			return errVault
		}
		allowed = p.Allows(access.ManageConfiguration, access.Scope{})
		return vaultEvent(ctx, tx, p.ID, change.Subject, change.Detail, "system.requested", allowed, now)
	})
	if err != nil || !allowed {
		return errVault
	}
	return nil
}

// CompleteSystemChange records an outcome that a system helper reported for
// actor at the given time. The same report counts once, also after a restart.
// The witness may already have taken the event over, so old reports are
// history and are left alone.
func (s *Store) CompleteSystemChange(ctx context.Context, actor string, change SystemChange, ok bool, at time.Time) error {
	now := time.Now().UTC()
	at = at.UTC().Truncate(time.Second)
	if !validID(actor) || !change.valid() || !validTime(at) || at.After(now.Add(time.Minute)) {
		return errVault
	}
	if at.Before(now.Add(-systemReportAge)) {
		return nil
	}
	return s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := systemEventsOpen(ctx, tx, 1); err != nil {
			return err
		}
		var known int
		if tx.QueryRowContext(ctx, "SELECT count(*) FROM vault_events WHERE action='system.completed' AND occurred=? AND actor=? AND subject=? AND job_id=?", at.Unix(), actor, change.Subject, change.Detail).Scan(&known) != nil {
			return errVault
		}
		if known != 0 {
			return nil
		}
		return vaultEvent(ctx, tx, actor, change.Subject, change.Detail, "system.completed", ok, at)
	})
}

// systemEventsOpen refuses a store in recovery and a ledger without room.
func systemEventsOpen(ctx context.Context, tx *sql.Tx, room int) error {
	var pending, count int
	if tx.QueryRowContext(ctx, "SELECT coalesce(max(recovery_pending),0) FROM vault_config").Scan(&pending) != nil || pending != 0 {
		return errVault
	}
	if tx.QueryRowContext(ctx, "SELECT count(*) FROM vault_events").Scan(&count) != nil || count > maxVaultEvents-room {
		return errVault
	}
	return nil
}
