package state

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

var errAgentAbsence = errors.New("agent safe retry evidence rejected")

// ResolveAgentAbsence is the guarded safe-retry resolve of the internal agent
// dispatch owner. A killed or unreachable agent execution stays reconciling and
// is never re-dispatched; requeueing it needs durable absence evidence. The
// caller may only pass Absent+Quiescent without a reference, and the evidence
// is re-read inside the resolving transaction, so a late observation or a
// changed admission blocks the transition atomically.
//
// The evidence is deliberately narrow: the execution is reconciling, its
// authenticated dispatch row belongs to this execution/job/policy/owner epoch,
// no observation was EVER recorded (no progress and no end), no repository
// secret was ever released for the job and the durable
// start window is known, positive and closed for at least quiet. Anything else
// keeps the claim fenced. quiet<=0 disables the transition.
func (s *Store) ResolveAgentAbsence(ctx context.Context, c Claim, now time.Time, quiet time.Duration, o Outcome) error {
	if quiet <= 0 || quiet > 30*24*time.Hour {
		return errAgentAbsence
	}
	if o.Status != Absent || !o.Quiescent || o.Reference != "" || o.RejectionDigest != "" {
		return errAgentAbsence
	}
	if o.JobID != c.ID || o.ExecutionID != c.ExecutionID {
		return errAgentAbsence
	}
	return s.resolve(ctx, c, now, o, false, func(ctx context.Context, tx *sql.Tx, current Claim) error {
		return checkedAgentAbsence(ctx, tx, current, now, quiet)
	})
}

// checkedAgentAbsence runs inside the resolve transaction. Quiescent is only
// asserted from evidence the shared store can re-check: no agent report ever
// arrived and the execution cannot legally start any more.
func checkedAgentAbsence(ctx context.Context, db schemaReader, c Claim, now time.Time, quiet time.Duration) error {
	if c.State != "reconciling" || !c.Reconciling {
		return errAgentAbsence
	}
	var identity string
	var sequence int64
	var hash, payload string
	if db.QueryRowContext(ctx, "SELECT identity_id,last_sequence,observation_hash,observation_json FROM agent_dispatches WHERE execution_id=? AND job_id=? AND policy_id=? AND owner_epoch=?", c.ExecutionID, c.ID, c.PolicyID, c.Epoch).Scan(&identity, &sequence, &hash, &payload) != nil {
		return errAgentAbsence
	}
	if !validID(identity) {
		return errAgentAbsence
	}
	if _, err := checkedDispatchObservation(sequence, hash, payload, c.ID, c.ExecutionID); err != nil || sequence != 0 || payload != "" {
		return errAgentAbsence
	}
	if !c.StartBeforeKnown || c.StartBefore.IsZero() || now.Before(c.StartBefore.Add(quiet)) {
		return errAgentAbsence
	}
	// Without the repository secret the agent cannot have opened or written
	// the repository. Any accepted release for this job (vault events carry no
	// execution identity, so earlier attempts count too) keeps it fenced.
	var released int
	if db.QueryRowContext(ctx, "SELECT count(*) FROM vault_events WHERE job_id=? AND action='secret.released' AND accepted=1", c.ID).Scan(&released) != nil || released != 0 {
		return errAgentAbsence
	}
	return nil
}
