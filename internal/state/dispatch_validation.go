package state

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"ur-backupos/internal/agentwire"
)

func migrateDispatchTx(ctx context.Context, tx *sql.Tx) error {
	if _, e := tx.ExecContext(ctx, dispatchTable); e != nil {
		return e
	}
	_, e := tx.ExecContext(ctx, "PRAGMA user_version=9")
	return e
}
func validateDispatches(ctx context.Context, db schemaReader) error {
	rejected := errors.New("dispatch state rejected")
	var count int
	if e := db.QueryRowContext(ctx, "SELECT count(*) FROM agent_dispatches").Scan(&count); e != nil || count > 4096 {
		return rejected
	}
	rows, e := db.QueryContext(ctx, `SELECT d.execution_id,d.job_id,d.last_sequence,d.observation_hash,d.observation_json FROM agent_dispatches d JOIN jobs j ON j.id=d.job_id JOIN job_runs r ON r.job_id=d.job_id JOIN policies p ON p.id=d.policy_id JOIN identities i ON i.id=d.identity_id WHERE j.policy_id=d.policy_id AND r.kind='backup' AND i.role='agent' AND EXISTS(SELECT 1 FROM identity_sources s WHERE s.identity_id=i.id AND s.source_id=p.source_id) AND EXISTS(SELECT 1 FROM identity_repositories t WHERE t.identity_id=i.id AND t.repository_id=p.target_id)`)
	if e != nil {
		return rejected
	}
	defer rows.Close()
	seen := 0
	for rows.Next() {
		var execution, job, digest, payload string
		var sequence int64
		if rows.Scan(&execution, &job, &sequence, &digest, &payload) != nil {
			return rejected
		}
		seen++
		if sequence == 0 {
			if digest != "" || payload != "" {
				return rejected
			}
			continue
		}
		report, e := agentwire.DecodeStatus([]byte(payload))
		if e != nil || report.JobID != job || report.ExecutionID != execution || report.Sequence != uint64(sequence) {
			return rejected
		}
		canonical, e := json.Marshal(report)
		if e != nil || string(canonical) != payload {
			return rejected
		}
		hash := sha256.Sum256(canonical)
		if hex.EncodeToString(hash[:]) != digest {
			return rejected
		}
	}
	if rows.Err() != nil || seen != count {
		return rejected
	}
	return nil
}
