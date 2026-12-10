package state

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"time"
	"ur-backupos/internal/privatefs"
)

// Migrate is deliberately separate from Open. The old database is copied and
// verified BEFORE any migration transaction. A backup does not authorize work
// against a backend until its real operations have been reconciled.
func Migrate(ctx context.Context, dir, backup string) (result error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	canonical, err := canonicalDestination(dir)
	if err != nil {
		return err
	}
	dest, err := canonicalDestination(backup)
	if err != nil {
		return err
	}
	if dest == canonical || strings.HasPrefix(dest, canonical+string(filepath.Separator)) {
		return errors.New("migration backup must be outside state directory")
	}
	s, err := openVersion(ctx, canonical, false, 18)
	if err != nil {
		s, err = openVersion(ctx, canonical, false, 17)
	}
	if err != nil {
		s, err = openVersion(ctx, canonical, false, 16)
	}
	if err != nil {
		s, err = openVersion(ctx, canonical, false, 15)
	}
	if err != nil {
		s, err = openVersion(ctx, canonical, false, 14)
	}
	if err != nil {
		s, err = openVersion(ctx, canonical, false, 13)
	}
	if err != nil {
		s, err = openVersion(ctx, canonical, false, 12)
	}
	if err != nil {
		s, err = openVersion(ctx, canonical, false, 11)
	}
	if err != nil {
		s, err = openVersion(ctx, canonical, false, 10)
	}
	if err != nil {
		s, err = openVersion(ctx, canonical, false, 9)
	}
	if err != nil {
		s, err = openVersion(ctx, canonical, false, 8)
	}
	if err != nil {
		s, err = openVersion(ctx, canonical, false, 7)
	}
	if err != nil {
		s, err = openVersion(ctx, canonical, false, 6)
	}
	if err != nil {
		s, err = openVersion(ctx, canonical, false, 5)
	}
	if err != nil {
		s, err = openVersion(ctx, canonical, false, 4)
	}
	if err != nil {
		s, err = openVersion(ctx, canonical, false, 3)
	}
	if err != nil {
		s, err = openVersion(ctx, canonical, false, 2)
	}
	if err != nil {
		s, err = openVersion(ctx, canonical, false, 1)
	}
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, s.Close()) }()
	if err = s.Backup(ctx, dest); err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return errors.New("begin schema migration")
	}
	defer tx.Rollback()
	if s.schema == 1 {
		if err = migrateJobsTx(ctx, tx); err != nil {
			return errors.New("job schema migration rejected")
		}
	}
	if s.schema <= 2 {
		if err = migrateIdentityTx(ctx, tx); err != nil {
			return errors.New("identity schema migration rejected")
		}
	}
	if s.schema <= 3 {
		if err = migrateVaultTx(ctx, tx); err != nil {
			return errors.New("vault schema migration rejected")
		}
	}
	data, readErr := privatefs.ReadPrivate(filepath.Join(dest, "state.db"), maxDatabaseBytes)
	if readErr != nil {
		return readErr
	}
	if s.schema <= 4 {
		if err = migrateAuditTx(ctx, tx, snapshotHash(data)); err != nil {
			return errors.New("audit schema migration rejected")
		}
	}
	if s.schema <= 5 {
		if err = migrateSecurityTx(ctx, tx); err != nil {
			return errors.New("security audit schema migration rejected")
		}
	}
	if s.schema <= 6 {
		if err = migrateConfigurationTx(ctx, tx); err != nil {
			return errors.New("configuration audit schema migration rejected")
		}
	}
	if s.schema <= 7 {
		if err = migratePoolsTx(ctx, tx); err != nil {
			return errors.New("job pool schema migration rejected")
		}
	}
	if s.schema <= 8 {
		if err = migrateDispatchTx(ctx, tx); err != nil {
			return err
		}
	}
	if s.schema <= 9 {
		if err = migrateAdmissionTx(ctx, tx); err != nil {
			return err
		}
	}
	if s.schema <= 10 {
		if err = migrateRestoreRequestsTx(ctx, tx); err != nil {
			return err
		}
	}
	if s.schema <= 11 {
		if err = migrateRestoreRejectionsTx(ctx, tx); err != nil {
			return err
		}
	}
	if s.schema <= 12 {
		if err = migrateCatalogRequestsTx(ctx, tx); err != nil {
			return err
		}
	}
	if s.schema <= 13 {
		if err = migrateDenialEventsTx(ctx, tx); err != nil {
			return errors.New("denial event schema migration rejected")
		}
	}
	if s.schema <= 14 {
		if err = migrateRetentionPinsTx(ctx, tx); err != nil {
			return errors.New("retention pin schema migration rejected")
		}
	}
	if s.schema <= 15 {
		if err = migratePruneRequestsTx(ctx, tx); err != nil {
			return errors.New("prune request schema migration rejected")
		}
	}
	if s.schema <= 16 {
		if err = migrateDbBackupsTx(ctx, tx); err != nil {
			return errors.New("database backup schema migration rejected")
		}
	}
	if s.schema <= 17 {
		if err = migrateSourceSelectionTx(ctx, tx); err != nil {
			return errors.New("source selection schema migration rejected")
		}
	}
	if s.schema <= 18 {
		if err = migrateJobTimesTx(ctx, tx); err != nil {
			return errors.New("job times schema migration rejected")
		}
	}
	if s.schema <= 19 {
		if err = migrateJobFailuresTx(ctx, tx); err != nil {
			return errors.New("job failure schema migration rejected")
		}
	}
	if s.schema <= 20 {
		if err = migrateConsoleAccountsTx(ctx, tx); err != nil {
			return errors.New("console account schema migration rejected")
		}
	}
	if err = validateVersion(ctx, tx, schemaVersion); err != nil {
		return errors.New("migrated state verification failed")
	}
	if err = tx.Commit(); err != nil {
		return errors.New("migration commit not confirmed; inspect state before retry")
	}
	return nil
}

func migrateIdentityTx(ctx context.Context, tx *sql.Tx) error {
	for _, name := range identityTables {
		if _, err := tx.ExecContext(ctx, tables[name]); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO identity_denials VALUES(1,0,0)"); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "PRAGMA user_version=3")
	return err
}

func migrateJobsTx(ctx context.Context, tx *sql.Tx) error {
	for _, name := range []string{"job_runs", "job_locks", "schedules"} {
		if _, err := tx.ExecContext(ctx, tablesV2[name]); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO job_runs(job_id,kind,state) SELECT id,'backup','queued' FROM jobs"); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "PRAGMA user_version=2")
	return err
}
