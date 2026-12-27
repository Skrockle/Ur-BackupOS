package state

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

const admissionTable = `CREATE TABLE execution_admissions (
 job_id TEXT PRIMARY KEY NOT NULL REFERENCES job_runs(job_id) ON DELETE RESTRICT,
 execution_id TEXT UNIQUE NOT NULL CHECK(length(execution_id)=32 AND execution_id NOT GLOB '*[^a-f0-9]*'),
 start_before INTEGER CHECK(start_before IS NULL OR start_before>=0)
) STRICT`

var errAdmission = errors.New("execution admission unavailable")

func migrateAdmissionTx(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, admissionTable); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO execution_admissions(job_id,execution_id,start_before) SELECT job_id,execution_id,NULL FROM job_runs WHERE execution_id!=''"); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "PRAGMA user_version=10")
	return err
}

func loadAdmission(ctx context.Context, db schemaReader, c *Claim) error {
	c.StartBefore = time.Time{}
	c.StartBeforeKnown = false
	if c.ExecutionID == "" {
		return nil
	}
	var deadline sql.NullInt64
	if err := db.QueryRowContext(ctx, "SELECT start_before FROM execution_admissions WHERE job_id=? AND execution_id=?", c.ID, c.ExecutionID).Scan(&deadline); err != nil {
		return errAdmission
	}
	return setAdmission(c, deadline)
}

func setAdmission(c *Claim, deadline sql.NullInt64) error {
	if !deadline.Valid {
		return nil
	}
	c.StartBeforeKnown = true
	if deadline.Int64 != 0 {
		c.StartBefore = time.Unix(0, deadline.Int64).UTC()
		if deadline.Int64 < 0 || !validTime(c.StartBefore) {
			return errAdmission
		}
	}
	return nil
}
func writeAdmission(ctx context.Context, tx *sql.Tx, c Claim) error {
	if !c.StartBeforeKnown || (!c.StartBefore.IsZero() && !validTime(c.StartBefore)) {
		return errAdmission
	}
	var deadline int64
	if !c.StartBefore.IsZero() {
		deadline = c.StartBefore.UnixNano()
	}
	_, err := tx.ExecContext(ctx, "INSERT INTO execution_admissions(job_id,execution_id,start_before) VALUES(?,?,?)", c.ID, c.ExecutionID, deadline)
	return err
}
func deleteAdmission(ctx context.Context, tx *sql.Tx, c Claim) error {
	result, err := tx.ExecContext(ctx, "DELETE FROM execution_admissions WHERE job_id=? AND execution_id=?", c.ID, c.ExecutionID)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil || count != 1 {
		return errAdmission
	}
	return nil
}
func validateAdmissions(ctx context.Context, db schemaReader) error {
	var count, expected int
	if db.QueryRowContext(ctx, "SELECT count(*) FROM execution_admissions").Scan(&count) != nil || count > maxJobs {
		return errAdmission
	}
	if db.QueryRowContext(ctx, "SELECT count(*) FROM job_runs WHERE execution_id!=''").Scan(&expected) != nil || count != expected {
		return errAdmission
	}
	rows, err := db.QueryContext(ctx, "SELECT a.start_before FROM execution_admissions a JOIN job_runs r ON r.job_id=a.job_id AND r.execution_id=a.execution_id WHERE r.execution_id!=''")
	if err != nil {
		return errAdmission
	}
	defer rows.Close()
	seen := 0
	for rows.Next() {
		var deadline sql.NullInt64
		if rows.Scan(&deadline) != nil {
			return errAdmission
		}
		seen++
		if deadline.Valid && (deadline.Int64 < 0 || (deadline.Int64 != 0 && !validTime(time.Unix(0, deadline.Int64)))) {
			return errAdmission
		}
	}
	if rows.Err() != nil || seen != count {
		return errAdmission
	}
	return nil
}
