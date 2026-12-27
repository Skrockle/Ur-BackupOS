package state

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
)

// ConfigurationMark changes whenever something is added, removed or replaced
// that only a configuration backup can bring back: computers, targets, plans,
// identities, console accounts and stored keys. Renewed certificates, sign-ins
// and backups leave it alone. It carries no value, only their digest.
func (s *Store) ConfigurationMark(ctx context.Context) (string, error) {
	return s.mark(ctx, []string{
		"SELECT id FROM sources ORDER BY id",
		"SELECT id FROM targets ORDER BY id",
		"SELECT id FROM policies ORDER BY id",
		"SELECT id||' '||role||' '||state FROM identities ORDER BY id",
		"SELECT identity_id||' '||password_hash||' '||totp_secret FROM console_accounts ORDER BY identity_id",
		"SELECT recipient FROM vault_config",
		"SELECT secret_id||' '||version FROM vault_versions ORDER BY secret_id,version",
	})
}

// HistoryMark changes with every finished job. A copy of the configuration
// from before does not list that job.
func (s *Store) HistoryMark(ctx context.Context) (string, error) {
	return s.mark(ctx, []string{"SELECT COUNT(*)||' '||COALESCE(MAX(finished),0) FROM job_times"})
}

func (s *Store) mark(ctx context.Context, queries []string) (string, error) {
	sum := sha256.New()
	err := s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		sum.Reset()
		for i, query := range queries {
			rows, err := tx.QueryContext(ctx, query)
			if err != nil {
				return err
			}
			for rows.Next() {
				var line string
				if err = rows.Scan(&line); err != nil {
					break
				}
				fmt.Fprintf(sum, "%d %s\n", i, line)
			}
			if err = errors.Join(err, rows.Err(), rows.Close()); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return "", errors.New("configuration unreadable")
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}
