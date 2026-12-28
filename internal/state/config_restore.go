package state

import (
	"context"
	"database/sql"
	"errors"

	"ur-backupos/internal/secrets"
)

// ErrWitnessed: a state with an independent witness is only released by it.
var ErrWitnessed = errors.New("state is bound to an independent audit witness")

// SavedConfiguration says what a saved state would bring back.
type SavedConfiguration struct {
	Computers  int      `json:"computers"`
	Accounts   []string `json:"accounts"`
	LastBackup int64    `json:"last_backup"` // unix time, zero if none
}

// CheckSaved decides whether this state, taken from a configuration backup,
// may be used again: no witness, no open recovery, and the vault key opens
// every stored version. It changes nothing.
func (s *Store) CheckSaved(ctx context.Context, identityFile string) (SavedConfiguration, error) {
	out := SavedConfiguration{Accounts: []string{}}
	info, err := s.AuditStatus(ctx)
	if err != nil {
		return out, errVault
	}
	if info.WitnessRequired {
		return out, ErrWitnessed
	}
	identity, err := secrets.ReadIdentity(identityFile)
	if err != nil {
		return out, err
	}
	err = s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		out.Accounts = []string{}
		if err := verifyVaultIdentity(ctx, tx, identity, false); err != nil {
			return err
		}
		if open, err := setupOpen(ctx, tx); err != nil || open {
			return errVault // would offer the first setup again
		}
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM identities WHERE role='agent' AND state='active'").Scan(&out.Computers); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, "SELECT a.identity_id FROM console_accounts a JOIN identities i ON i.id=a.identity_id WHERE i.state='active' ORDER BY a.identity_id LIMIT 256")
		if err != nil {
			return err
		}
		for rows.Next() {
			var id string
			if err = rows.Scan(&id); err != nil {
				break
			}
			out.Accounts = append(out.Accounts, id)
		}
		return errors.Join(err, rows.Err(), rows.Close())
	})
	if err != nil {
		return out, err
	}
	snapshot, err := s.Snapshot(ctx)
	if err != nil {
		return out, err
	}
	for _, j := range snapshot.Jobs {
		if j.Kind == "backup" && j.State == "succeeded" {
			out.LastBackup = max(out.LastBackup, j.FinishedAt)
		}
	}
	return out, nil
}

// BlockIntake stops handing out executions while computers wait for their
// release after a configuration was put back. It is separate from HoldIntake:
// a cancelled restart must not end it.
func (s *Store) BlockIntake(blocked bool) { s.blocked.Store(blocked) }
