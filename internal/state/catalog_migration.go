package state

import (
	"context"
	"database/sql"
	"errors"
)

var jobRunChildren = []string{"job_locks", "pool_jobs", "execution_admissions", "restore_requests", "restore_rejections"}

// Rebuild only the known fixed graph, keeping foreign keys on. TEMP copies have
// no references; memory-only temp storage avoids plaintext metadata in /tmp.
func rebuildJobRunsTx(ctx context.Context, tx *sql.Tx, definition string) error {
	var fk, temp int
	if tx.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&fk) != nil || fk != 1 || tx.QueryRowContext(ctx, "PRAGMA temp_store").Scan(&temp) != nil || temp != 2 {
		return errors.New("protected job migration unavailable")
	}
	names := append([]string{"job_runs"}, jobRunChildren...)
	for _, name := range names {
		if _, err := tx.ExecContext(ctx, "CREATE TEMP TABLE catalog_before_"+name+" AS SELECT * FROM main."+name); err != nil {
			return err
		}
	}
	for _, name := range jobRunChildren {
		if _, err := tx.ExecContext(ctx, "DROP TABLE main."+name); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, "DROP TABLE main.job_runs"); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, definition); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO main.job_runs SELECT * FROM temp.catalog_before_job_runs"); err != nil {
		return err
	}
	for _, name := range jobRunChildren {
		if _, err := tx.ExecContext(ctx, tablesV12[name]); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO main."+name+" SELECT * FROM temp.catalog_before_"+name); err != nil {
			return err
		}
	}
	for _, name := range names {
		if _, err := tx.ExecContext(ctx, "DROP TABLE temp.catalog_before_"+name); err != nil {
			return err
		}
	}
	return nil
}
func migrateCatalogRequestsTx(ctx context.Context, tx *sql.Tx) error {
	if err := rebuildJobRunsTx(ctx, tx, tablesV13["job_runs"]); err != nil {
		return err
	}
	for _, q := range []string{catalogRequestTable, "ALTER TABLE vault_events RENAME TO before_catalog_events", tablesV13["vault_events"], "INSERT INTO vault_events SELECT * FROM before_catalog_events", "DROP TABLE before_catalog_events", "PRAGMA user_version=13"} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	return nil
}
