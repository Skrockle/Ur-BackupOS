package state

import (
	"context"
	"database/sql"
)

// RejectionEvidence is historical integrity metadata, never execution authority.
type RejectionEvidence struct{ JobID, PolicyID, ExecutionID, Digest string }

func (s *Store) RestoreRejectionInventory(ctx context.Context) ([]RejectionEvidence, error) {
	if s.schema < 12 {
		return nil, errRejectionEvidence
	}
	var result []RejectionEvidence
	err := s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := validateRestoreRejections(ctx, tx); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, "SELECT e.job_id,j.policy_id,e.execution_id,e.proof_digest FROM restore_rejections e JOIN jobs j ON j.id=e.job_id ORDER BY e.job_id LIMIT ?", maxJobs+1)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var e RejectionEvidence
			if err := rows.Scan(&e.JobID, &e.PolicyID, &e.ExecutionID, &e.Digest); err != nil {
				return err
			}
			result = append(result, e)
			if len(result) > maxJobs {
				return errRejectionEvidence
			}
		}
		return rows.Err()
	})
	return result, err
}
