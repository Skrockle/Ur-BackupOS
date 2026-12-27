package state

import (
	"context"
	"database/sql"
	"errors"
)

const restoreRejectionTable = `CREATE TABLE restore_rejections (job_id TEXT PRIMARY KEY NOT NULL REFERENCES job_runs(job_id) ON DELETE RESTRICT, execution_id TEXT NOT NULL CHECK(length(execution_id)=32 AND execution_id NOT GLOB '*[^a-f0-9]*'), proof_digest TEXT NOT NULL CHECK(length(proof_digest)=64 AND proof_digest NOT GLOB '*[^a-f0-9]*')) STRICT`

var errRejectionEvidence = errors.New("invalid restore rejection evidence")

// RestoreRejectionDigest returns internal historical integrity binding only.
// It grants no job claim, secret, native start or resource-release authority.
func (s *Store) RestoreRejectionDigest(ctx context.Context, c Claim) (string, error) {
	if s.schema < 12 || c.Kind != "restore" || !validID(c.ID) || !validRandomID(c.ExecutionID) {
		return "", errRejectionEvidence
	}
	var digest string
	err := s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, "SELECT e.proof_digest FROM restore_rejections e JOIN job_runs r ON r.job_id=e.job_id WHERE e.job_id=? AND e.execution_id=? AND r.execution_id=e.execution_id AND r.kind='restore' AND r.state='failed' AND r.backend_ref=''", c.ID, c.ExecutionID).Scan(&digest)
	})
	if err != nil || !validFingerprint(digest) {
		return "", errRejectionEvidence
	}
	return digest, nil
}

func migrateRestoreRejectionsTx(ctx context.Context, tx *sql.Tx) error {
	for _, query := range []string{restoreRejectionTable, "PRAGMA user_version=12"} {
		if _, err := tx.ExecContext(ctx, query); err != nil {
			return err
		}
	}
	return nil
}

func validateRestoreRejections(ctx context.Context, db schemaReader) error {
	rows, err := db.QueryContext(ctx, "SELECT e.job_id,e.execution_id,e.proof_digest,r.kind,r.state,r.execution_id,r.backend_ref FROM restore_rejections e JOIN job_runs r ON r.job_id=e.job_id ORDER BY e.job_id LIMIT ?", maxJobs+1)
	if err != nil {
		return err
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		var id, execution, digest, kind, status, current, reference string
		if err := rows.Scan(&id, &execution, &digest, &kind, &status, &current, &reference); err != nil {
			return err
		}
		count++
		if count > maxJobs || !validID(id) || !validRandomID(execution) || !validFingerprint(digest) || execution != current || kind != "restore" || status != "failed" || reference != "" {
			return errRejectionEvidence
		}
	}
	return rows.Err()
}
