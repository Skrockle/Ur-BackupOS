package state

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode"
)

// Failure stages and classes are a closed catalog: the cause shown to an
// operator never carries free text, paths or backend output.
var failureStages = map[string]bool{"execute": true, "inspect": true, "destination": true, "process": true, "root-check": true, "verification": true, "evidence": true}
var failureClasses = map[string]bool{"uncertain": true, "unavailable": true, "identity": true, "fenced": true, "canceled": true, "other": true, "quota": true}

var errFailureRecord = errors.New("invalid failure cause")

// RecordFailure keeps the bounded cause of the latest failed or uncertain step
// of an execution. It is display evidence only and never changes job state or
// locks; it is refused once the execution is no longer the job's current one.
func (s *Store) RecordFailure(ctx context.Context, c Claim, stage, class string, now time.Time) error {
	if s.schema < 20 || !failureStages[stage] || !failureClasses[class] || !validID(c.ID) || !validRandomID(c.ExecutionID) || !validTime(now) {
		return errFailureRecord
	}
	return s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var execution string
		if err := tx.QueryRowContext(ctx, "SELECT execution_id FROM job_runs WHERE job_id=?", c.ID).Scan(&execution); err != nil || execution != c.ExecutionID {
			return errFailureRecord
		}
		_, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO job_failures(job_id,execution_id,stage,class,recorded) VALUES(?,?,?,?,?)", c.ID, c.ExecutionID, stage, class, now.UTC().Unix())
		return err
	})
}

// Abandoned is the result of AbandonRestore: the closed execution and the
// destination whose managed box the operator must set aside.
type Abandoned struct {
	JobID         string `json:"job_id"`
	ExecutionID   string `json:"execution_id"`
	PolicyID      string `json:"policy_id"`
	DestinationID string `json:"destination_id"`
	// Already reports that an earlier run closed the execution; only the file
	// step may still be outstanding.
	Already bool `json:"already"`
}

var ErrAbandonRefused = errors.New("restore abandon refused")

func validReason(reason string) bool {
	if len(reason) == 0 || len(reason) > 200 || strings.TrimSpace(reason) != reason {
		return false
	}
	for _, r := range reason {
		if !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}

// AbandonRestore is the operator path for a restore that hangs in
// reconciliation: it marks exactly the named execution failed, releases its
// locks and records the decision. The caller makes sure that nothing runs for
// the plan: the server is stopped, or its startup check fenced the plan. A live
// lease, a known commit or a recorded permanent rejection refuse it. Repeating it for an already abandoned
// execution reports Already and changes nothing.
func (s *Store) AbandonRestore(ctx context.Context, jobID, executionID, reason string, now time.Time) (Abandoned, error) {
	result := Abandoned{JobID: jobID, ExecutionID: executionID}
	if s.schema < 20 || !validID(jobID) || !validRandomID(executionID) || !validReason(reason) || !validTime(now) {
		return result, ErrAbandonRefused
	}
	err := s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var kind, state, execution, token, ref string
		var lease int64
		if err := tx.QueryRowContext(ctx, "SELECT kind,state,execution_id,claim_token,lease_until,backend_ref FROM job_runs WHERE job_id=?", jobID).Scan(&kind, &state, &execution, &token, &lease, &ref); err != nil {
			return ErrAbandonRefused
		}
		if kind != "restore" || execution != executionID {
			return ErrAbandonRefused
		}
		request, err := readRestoreRequest(ctx, tx, jobID)
		if err != nil {
			return ErrAbandonRefused
		}
		result.PolicyID, result.DestinationID = request.PolicyID, request.DestinationID
		var recorded string
		switch err := tx.QueryRowContext(ctx, "SELECT execution_id FROM restore_abandons WHERE job_id=?", jobID).Scan(&recorded); {
		case err == nil:
			if state != "failed" || recorded != executionID {
				return ErrAbandonRefused
			}
			result.Already = true
			return nil
		case !errors.Is(err, sql.ErrNoRows):
			return err
		}
		if state != "reconciling" && state != "running" || ref != "" || token != "" && lease > now.UnixNano() {
			return ErrAbandonRefused
		}
		var rejected int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM restore_rejections WHERE job_id=?", jobID).Scan(&rejected); err != nil || rejected != 0 {
			return ErrAbandonRefused
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM job_locks WHERE job_id=? AND execution_id=?", jobID, executionID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE job_runs SET state='failed',claim_token='',owner_epoch='',lease_until=0,next_run=0 WHERE job_id=? AND execution_id=?", jobID, executionID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO job_times(job_id,finished) VALUES(?,?)", jobID, now.UTC().Unix()); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO restore_abandons(job_id,execution_id,reason,recorded) VALUES(?,?,?,?)", jobID, executionID, reason, now.UTC().Unix())
		return err
	})
	if err != nil {
		return Abandoned{JobID: jobID, ExecutionID: executionID}, err
	}
	return result, nil
}

// AbandonedRestore is a closed execution of a plan and the recorded reason.
type AbandonedRestore struct {
	Abandoned
	Reason   string
	Recorded time.Time
}

// AbandonedRestores lists the closed executions of a plan, so that an
// interrupted file step can be completed before the plan opens again.
func (s *Store) AbandonedRestores(ctx context.Context, policy string) ([]AbandonedRestore, error) {
	if s.schema < 20 || !validID(policy) {
		return nil, ErrAbandonRefused
	}
	var out []AbandonedRestore
	err := s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		out = nil
		rows, err := tx.QueryContext(ctx, "SELECT a.job_id,a.execution_id,a.reason,a.recorded,i.destination_id FROM restore_abandons a JOIN jobs j ON j.id=a.job_id JOIN restore_requests i ON i.job_id=a.job_id WHERE j.policy_id=? ORDER BY a.job_id", policy)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			a := AbandonedRestore{Abandoned: Abandoned{PolicyID: policy, Already: true}}
			var at int64
			if err := rows.Scan(&a.JobID, &a.ExecutionID, &a.Reason, &at, &a.DestinationID); err != nil {
				return err
			}
			a.Recorded = time.Unix(at, 0).UTC()
			out = append(out, a)
		}
		return rows.Err()
	})
	return out, err
}

// ExecutionKnown reports whether any job run still names the execution. An
// orphaned restore box may only be set aside when no run claims it.
func (s *Store) ExecutionKnown(ctx context.Context, executionID string) (bool, error) {
	if !validRandomID(executionID) {
		return false, errors.New("invalid execution")
	}
	var count int
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM job_runs WHERE execution_id=?", executionID).Scan(&count); err != nil {
		return false, err
	}
	return count != 0, nil
}

func validateJobFailures(ctx context.Context, db schemaReader) error {
	var bad int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM restore_abandons a JOIN job_runs r ON r.job_id=a.job_id WHERE r.kind!='restore' OR r.state!='failed' OR r.execution_id!=a.execution_id").Scan(&bad); err != nil || bad != 0 {
		return errors.New("invalid restore abandon record")
	}
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM job_failures f JOIN job_runs r ON r.job_id=f.job_id WHERE r.execution_id!=f.execution_id AND r.execution_id!=''").Scan(&bad); err != nil {
		return errors.New("invalid failure cause")
	}
	return nil
}
