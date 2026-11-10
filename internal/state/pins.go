package state

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"ur-backupos/internal/access"
)

const maxRetentionPins = 4096

var errPin = errors.New("retention pin operation rejected")

// RetentionPin takes one committed snapshot of one repository explicitly out
// of retention, with a reason and creator. The pin is a durable protection
// record, never a deletion permission.
type RetentionPin struct {
	ID           string
	RepositoryID string
	SnapshotID   string
	Reason       string
	CreatedBy    string
	Created      time.Time
}

func validRetentionPin(p RetentionPin) bool {
	return len(p.ID) == 32 && validID(p.RepositoryID) && validFingerprint(p.SnapshotID) && len(p.Reason) <= 256
}

// CreateRetentionPin atomically admits a pin over the shared owner: the
// current rights are re-checked in the write transaction, the recovery gate
// blocks mutation, the repository must exist and one pin per snapshot and
// repository is enforced. The committed audit event is part of the same
// transaction.
func (s *Store) CreateRetentionPin(ctx context.Context, c VaultCaller, pin RetentionPin) error {
	if !validRetentionPin(pin) {
		return errPin
	}
	return s.vaultOperation(ctx, c, "retention.pinned", pin.ID, func(ctx context.Context, tx *sql.Tx, actor access.Principal) error {
		if !actor.Allows(access.ManageConfiguration, access.Scope{}) {
			return errPin
		}
		var pending, count int
		if tx.QueryRowContext(ctx, "SELECT coalesce(max(recovery_pending),0) FROM vault_config").Scan(&pending) != nil || pending != 0 {
			return errPin
		}
		if tx.QueryRowContext(ctx, "SELECT count(*) FROM retention_pins").Scan(&count) != nil || count >= maxRetentionPins {
			return errors.New("retention pin capacity reached")
		}
		if tx.QueryRowContext(ctx, "SELECT count(*) FROM retention_pins WHERE repository_id=? AND snapshot_id=?", pin.RepositoryID, pin.SnapshotID).Scan(&count) != nil || count != 0 {
			return errors.New("retention pin duplicate")
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO retention_pins(id,repository_id,snapshot_id,reason,created,created_by) VALUES(?,?,?,?,?,?)", pin.ID, pin.RepositoryID, pin.SnapshotID, pin.Reason, time.Now().UTC().Unix(), actor.ID)
		return err
	})
}

// DeleteRetentionPin removes a pin over the shared owner with the same
// recovery gate and rights re-check; the audit event is part of the same
// transaction.
func (s *Store) DeleteRetentionPin(ctx context.Context, c VaultCaller, id string) error {
	if !validID(id) || len(id) != 32 {
		return errPin
	}
	return s.vaultOperation(ctx, c, "retention.unpinned", id, func(ctx context.Context, tx *sql.Tx, actor access.Principal) error {
		if !actor.Allows(access.ManageConfiguration, access.Scope{}) {
			return errPin
		}
		var pending int
		if tx.QueryRowContext(ctx, "SELECT coalesce(max(recovery_pending),0) FROM vault_config").Scan(&pending) != nil || pending != 0 {
			return errPin
		}
		result, err := tx.ExecContext(ctx, "DELETE FROM retention_pins WHERE id=?", id)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil || n != 1 {
			return errors.New("retention pin unknown")
		}
		return nil
	})
}

// RetentionPins lists the durable pins, newest first, bounded.
func (s *Store) RetentionPins(ctx context.Context) ([]RetentionPin, error) {
	var out []RetentionPin
	err := s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT id,repository_id,snapshot_id,reason,created,created_by FROM retention_pins ORDER BY created DESC, id LIMIT 4097")
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var p RetentionPin
			var created int64
			if err = rows.Scan(&p.ID, &p.RepositoryID, &p.SnapshotID, &p.Reason, &created, &p.CreatedBy); err != nil {
				return err
			}
			p.Created = time.Unix(created, 0).UTC()
			out = append(out, p)
		}
		return rows.Err()
	})
	return out, err
}
