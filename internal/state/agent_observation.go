package state

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"time"
	"ur-backupos/internal/agentwire"
)

// RecordAgentStatus persists only untrusted progress for a pre-bound execution.
// No status report changes job outcome, lease or resource ownership.
func (s *Store) RecordAgentStatus(ctx context.Context, fingerprint string, data []byte, now time.Time) error {
	report, e := agentwire.DecodeStatus(data)
	if e != nil || !validTime(now) {
		return errDispatch
	}
	canonical, e := json.Marshal(report)
	if e != nil {
		return errDispatch
	}
	sum := sha256.Sum256(canonical)
	digest := hex.EncodeToString(sum[:])
	return s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if s.checkAgentObservationTx(ctx, tx, fingerprint, report, now) != nil {
			return errDispatch
		}
		principal, e := authenticateIdentity(ctx, tx, fingerprint, now)
		if e != nil {
			return errDispatch
		}
		var sequence int64
		var previousHash, payload string
		e = tx.QueryRowContext(ctx, `SELECT last_sequence,observation_hash,observation_json FROM agent_dispatches WHERE execution_id=? AND job_id=? AND identity_id=? AND owner_epoch=?`, report.ExecutionID, report.JobID, principal.ID, s.epoch).Scan(&sequence, &previousHash, &payload)
		if e != nil {
			return errDispatch
		}
		if report.Sequence == uint64(sequence) {
			if digest == previousHash && string(canonical) == payload {
				return nil
			}
			return errDispatch
		}
		if report.Sequence < uint64(sequence) {
			return errDispatch
		}
		if sequence > 0 {
			previous, e := agentwire.DecodeStatus([]byte(payload))
			if e != nil {
				return errDispatch
			}
			encoded, e := json.Marshal(previous)
			priorHash := sha256.Sum256(encoded)
			if e != nil || string(encoded) != payload || hex.EncodeToString(priorHash[:]) != previousHash || previous.Sequence != uint64(sequence) || previous.JobID != report.JobID || previous.ExecutionID != report.ExecutionID {
				return errDispatch
			}
			if previous.Phase == "failed" || previous.Phase == "awaiting_reconciliation" || report.FilesObserved < previous.FilesObserved || report.BytesObserved < previous.BytesObserved || (previous.Phase == "uploading" && report.Phase == "scanning") {
				return errDispatch
			}
		}
		result, e := tx.ExecContext(ctx, "UPDATE agent_dispatches SET last_sequence=?,observation_hash=?,observation_json=? WHERE execution_id=? AND last_sequence=?", report.Sequence, digest, string(canonical), report.ExecutionID, sequence)
		if e != nil {
			return errDispatch
		}
		n, e := result.RowsAffected()
		if e != nil || n != 1 {
			return errDispatch
		}
		return nil
	})
}
