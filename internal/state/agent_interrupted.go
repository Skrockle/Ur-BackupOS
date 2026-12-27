package state

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// interruptedAttempts is how many executions one agent backup may take before
// it ends as failed. 1 means no automatic repetition: the next scheduled job
// is the next try (docs/architecture/2026-12-27-agent-interrupted-backup.md).
const interruptedAttempts = 3

var errAgentInterrupted = errors.New("interrupted agent backup not releasable")

// ResolveAgentInterrupted ends an agent execution that did not succeed and
// queues the job again, or fails it after interruptedAttempts. It never reports
// success and never deletes a snapshot.
//
// The caller must already have closed the repository to exactly this execution
// and waited for its running requests: that closed access is the proof that the
// execution cannot change the repository any more, whatever the computer does.
//
// An execution whose computer reported the end of its backup is only released
// with checked, meaning the completion owner compared the repository and found
// that the backup is not the complete one. Without that check it stays.
//
// With full the storage limit of the computer was reached. That ends the job at
// once: every further attempt would meet the same limit.
func (s *Store) ResolveAgentInterrupted(ctx context.Context, c Claim, now time.Time, checked, full bool) error {
	if c.Kind != "backup" {
		return errAgentInterrupted
	}
	stage, class := "execute", "canceled"
	if checked {
		stage, class = "verification", "other"
	}
	last := interruptedAttempts
	if full {
		class, last = "quota", 1
	}
	o := Outcome{JobID: c.ID, ExecutionID: c.ExecutionID, Status: Absent, Quiescent: true, lastAttempt: last}
	return s.resolve(ctx, c, now, o, false, func(ctx context.Context, tx *sql.Tx, current Claim) error {
		phase, err := agentPhase(ctx, tx, current)
		if err != nil || (phase == "ended") != checked {
			return errAgentInterrupted
		}
		_, err = tx.ExecContext(ctx, "INSERT OR REPLACE INTO job_failures(job_id,execution_id,stage,class,recorded) VALUES(?,?,?,?,?)", current.ID, current.ExecutionID, stage, class, now.UTC().Unix())
		return err
	})
}

// AgentPhase returns the last phase the computer reported for a held claim,
// empty without a report. It is an unverified observation.
func (s *Store) AgentPhase(ctx context.Context, c Claim, now time.Time) (string, error) {
	var phase string
	err := s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		current, err := s.checkedClaim(ctx, tx, c, now)
		if err != nil {
			return err
		}
		phase, err = agentPhase(ctx, tx, current)
		return err
	})
	return phase, err
}

// agentPhase accepts a missing dispatch row: the server stopped between claim
// and binding, so the execution was never offered to a computer.
func agentPhase(ctx context.Context, db schemaReader, c Claim) (string, error) {
	var job, policy, hash, payload string
	var sequence int64
	err := db.QueryRowContext(ctx, "SELECT job_id,policy_id,last_sequence,observation_hash,observation_json FROM agent_dispatches WHERE execution_id=?", c.ExecutionID).Scan(&job, &policy, &sequence, &hash, &payload)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil || job != c.ID || policy != c.PolicyID {
		return "", errDispatch
	}
	report, err := checkedDispatchObservation(sequence, hash, payload, c.ID, c.ExecutionID)
	return report.Phase, err
}
