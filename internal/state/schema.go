package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

const schemaVersion = 2
const applicationID = 0x55524231
const maxObjects = 4096
const maxDatabaseBytes = 64 << 20

// No secrets or executable configuration belongs in this initial metadata schema.
var tablesV1 = map[string]string{
	"sources":  `CREATE TABLE sources (id TEXT PRIMARY KEY NOT NULL CHECK(length(id) BETWEEN 1 AND 64 AND id GLOB '[a-z0-9]*' AND id NOT GLOB '*[^a-z0-9_-]*'), kind TEXT NOT NULL CHECK(kind IN ('linux','windows','qnap','unraid','macos'))) STRICT`,
	"targets":  `CREATE TABLE targets (id TEXT PRIMARY KEY NOT NULL CHECK(length(id) BETWEEN 1 AND 64 AND id GLOB '[a-z0-9]*' AND id NOT GLOB '*[^a-z0-9_-]*'), kind TEXT NOT NULL CHECK(kind IN ('local','usb','s3'))) STRICT`,
	"policies": `CREATE TABLE policies (id TEXT PRIMARY KEY NOT NULL CHECK(length(id) BETWEEN 1 AND 64 AND id GLOB '[a-z0-9]*' AND id NOT GLOB '*[^a-z0-9_-]*'), source_id TEXT NOT NULL REFERENCES sources(id) ON DELETE RESTRICT, target_id TEXT NOT NULL REFERENCES targets(id) ON DELETE RESTRICT) STRICT`,
	"jobs":     `CREATE TABLE jobs (id TEXT PRIMARY KEY NOT NULL CHECK(length(id) BETWEEN 1 AND 64 AND id GLOB '[a-z0-9]*' AND id NOT GLOB '*[^a-z0-9_-]*'), policy_id TEXT NOT NULL REFERENCES policies(id) ON DELETE RESTRICT, state TEXT NOT NULL CHECK(state = 'queued')) STRICT`,
}

var tables = func() map[string]string {
	result := map[string]string{}
	for name, sql := range tablesV1 {
		result[name] = sql
	}
	result["job_runs"] = `CREATE TABLE job_runs (job_id TEXT PRIMARY KEY NOT NULL REFERENCES jobs(id) ON DELETE RESTRICT, kind TEXT NOT NULL CHECK(kind IN ('backup','archive','restore','prune')), archive_target_id TEXT REFERENCES targets(id) ON DELETE RESTRICT, state TEXT NOT NULL CHECK(state IN ('queued','running','reconciling','succeeded','failed')), attempt INTEGER NOT NULL DEFAULT 0 CHECK(attempt BETWEEN 0 AND 3), execution_id TEXT NOT NULL DEFAULT '', claim_token TEXT NOT NULL DEFAULT '', owner_epoch TEXT NOT NULL DEFAULT '', lease_until INTEGER NOT NULL DEFAULT 0 CHECK(lease_until >= 0), next_run INTEGER NOT NULL DEFAULT 0 CHECK(next_run >= 0), backend_ref TEXT NOT NULL DEFAULT '' CHECK(length(backend_ref) <= 64), CHECK((kind = 'archive' AND archive_target_id IS NOT NULL) OR (kind != 'archive' AND archive_target_id IS NULL))) STRICT`
	result["job_locks"] = `CREATE TABLE job_locks (resource TEXT PRIMARY KEY NOT NULL CHECK(length(resource) BETWEEN 1 AND 72), job_id TEXT NOT NULL REFERENCES job_runs(job_id) ON DELETE RESTRICT, execution_id TEXT NOT NULL CHECK(length(execution_id) = 32)) STRICT`
	result["schedules"] = `CREATE TABLE schedules (id TEXT PRIMARY KEY NOT NULL CHECK(length(id) BETWEEN 1 AND 64 AND id GLOB '[a-z0-9]*' AND id NOT GLOB '*[^a-z0-9_-]*'), policy_id TEXT NOT NULL REFERENCES policies(id) ON DELETE RESTRICT, zone TEXT NOT NULL CHECK(length(zone) BETWEEN 1 AND 128), hour INTEGER NOT NULL CHECK(hour BETWEEN 0 AND 23), minute INTEGER NOT NULL CHECK(minute BETWEEN 0 AND 59), last_date TEXT NOT NULL DEFAULT '' CHECK(length(last_date) IN (0,10))) STRICT`
	return result
}()

func migrateInitial(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, name := range []string{"sources", "targets", "policies", "jobs", "job_runs", "job_locks", "schedules"} {
		if _, err = tx.ExecContext(ctx, tables[name]); err != nil {
			return err
		}
	}
	for _, query := range []string{fmt.Sprintf("PRAGMA application_id=%d", applicationID), fmt.Sprintf("PRAGMA user_version=%d", schemaVersion)} {
		if _, err = tx.ExecContext(ctx, query); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func validateSchema(ctx context.Context, db *sql.DB) error {
	return validateVersion(ctx, db, schemaVersion)
}

type schemaReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func validateVersion(ctx context.Context, db schemaReader, expected int) error {
	definitions := tables
	if expected == 1 {
		definitions = tablesV1
	}
	var app, version int
	var pageSize int
	if err := db.QueryRowContext(ctx, "PRAGMA page_size").Scan(&pageSize); err != nil || pageSize != 4096 {
		return errors.New("unsupported state page size")
	}
	if err := db.QueryRowContext(ctx, "PRAGMA application_id").Scan(&app); err != nil {
		return err
	}
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if app != applicationID || version != expected {
		return errors.New("foreign or unsupported state schema")
	}
	rows, err := db.QueryContext(ctx, "SELECT type,name,sql FROM sqlite_schema WHERE name NOT LIKE 'sqlite_%'")
	if err != nil {
		return err
	}
	seen := 0
	for rows.Next() {
		var kind, name, definition string
		if err = rows.Scan(&kind, &name, &definition); err != nil {
			break
		}
		if kind != "table" || definitions[name] == "" || strings.Join(strings.Fields(definition), " ") != strings.Join(strings.Fields(definitions[name]), " ") {
			err = errors.New("unrecognized state schema")
			break
		}
		seen++
	}
	rowErr := rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	if rowErr != nil {
		return rowErr
	}
	if seen != len(definitions) {
		return errors.New("incomplete state schema")
	}
	var integrity string
	if err = db.QueryRowContext(ctx, "PRAGMA integrity_check(1)").Scan(&integrity); err != nil || integrity != "ok" {
		return errors.New("state integrity check failed")
	}
	rows, err = db.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		return err
	}
	hasViolation := rows.Next()
	rowErr = rows.Err()
	rows.Close()
	if hasViolation || rowErr != nil {
		return errors.New("state references invalid")
	}
	for _, name := range []string{"sources", "targets", "policies", "jobs"} {
		var count int
		if err = db.QueryRowContext(ctx, "SELECT count(*) FROM "+name).Scan(&count); err != nil || count > maxObjects {
			return errors.New("state object limit exceeded")
		}
	}
	if expected == 2 {
		return validateJobs(ctx, db)
	}
	return nil
}
