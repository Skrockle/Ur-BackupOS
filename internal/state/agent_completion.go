package state

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// AgentCompletionCandidate binds a currently held protected backup execution to
// its authenticated dispatch row for the independent server-side completion
// owner. It conveys inspection rights only; it never grants authority to run
// work, renew a lease outside the owning owner, or release secrets.
type AgentCompletionCandidate struct {
	Claim    Claim
	Identity string
	Phase    string
}

// checkedAgentCompletionObservation re-reads the authenticated dispatch
// observation inside the resolving transaction. The evidence contract requires
// the last durable observation to be exactly the terminal process-end report
// ("ended"): a negative observation recorded in between must block the commit,
// and so must silence — a progress-only or missing observation proves no
// process end. Unreadable dispatch evidence fails closed as well, and so does
// a foreign epoch while the execution runs. A reconciling execution was
// dispatched by an earlier server run; its claim is held by this one. The terminal observation admits; it never asserts the backend outcome.
func checkedAgentCompletionObservation(ctx context.Context, db schemaReader, c Claim, epoch string) error {
	var identity string
	var sequence int64
	var hash, payload string
	if db.QueryRowContext(ctx, "SELECT identity_id,last_sequence,observation_hash,observation_json FROM agent_dispatches WHERE execution_id=? AND job_id=? AND policy_id=? AND (owner_epoch=? OR ?)", c.ExecutionID, c.ID, c.PolicyID, epoch, c.Reconciling).Scan(&identity, &sequence, &hash, &payload) != nil {
		return errDispatch
	}
	if !validID(identity) {
		return errDispatch
	}
	report, err := checkedDispatchObservation(sequence, hash, payload, c.ID, c.ExecutionID)
	if err != nil {
		return errDispatch
	}
	if report.Phase != "ended" {
		return errDispatch
	}
	return nil
}

// AgentCompletionCandidates observes only existing agent dispatches whose
// claims are currently held: running/reconciling state with a live lease, kind
// backup, current owner epoch (for a reconciling execution that of the claim,
// so an ended backup is still checked after a restart), dispatch row bound to the same job/policy, and
// the terminal process-end observation "ended" as the last report. Read
// only: no outcome, lease or lock changes. Corrupted dispatch evidence fails
// the whole observation instead of silently disappearing.
func (s *Store) AgentCompletionCandidates(ctx context.Context, now time.Time) ([]AgentCompletionCandidate, error) {
	if !validTime(now) {
		return nil, errDispatch
	}
	result := []AgentCompletionCandidate{}
	e := s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var pending int
		if tx.QueryRowContext(ctx, "SELECT coalesce(max(recovery_pending),0) FROM vault_config").Scan(&pending) != nil || pending != 0 {
			return errDispatch
		}
		rows, e := tx.QueryContext(ctx, "SELECT "+claimColumns+",d.identity_id,d.last_sequence,d.observation_hash,d.observation_json FROM jobs j JOIN job_runs r ON r.job_id=j.id JOIN agent_dispatches d ON d.execution_id=r.execution_id AND d.job_id=j.id AND d.policy_id=j.policy_id WHERE r.state IN ('running','reconciling') AND r.kind='backup' AND r.claim_token!='' AND r.lease_until>? AND r.owner_epoch=? AND (d.owner_epoch=r.owner_epoch OR r.state='reconciling') ORDER BY j.id LIMIT 8", now.UnixNano(), s.epoch)
		if e != nil {
			return errDispatch
		}
		var candidates []AgentCompletionCandidate
		for rows.Next() {
			var candidate AgentCompletionCandidate
			var lease, sequence int64
			var hash, payload string
			if e := rows.Scan(&candidate.Claim.ID, &candidate.Claim.PolicyID, &candidate.Claim.State, &candidate.Claim.Kind, &candidate.Claim.ArchiveTargetID, &candidate.Claim.Attempt, &candidate.Claim.ExecutionID, &candidate.Claim.Token, &candidate.Claim.Epoch, &lease, &candidate.Claim.Reference, &candidate.Identity, &sequence, &hash, &payload); e != nil {
				rows.Close()
				return errDispatch
			}
			candidate.Claim.LeaseUntil = time.Unix(0, lease).UTC()
			candidate.Claim.Reconciling = candidate.Claim.State == "reconciling"
			report, e := checkedDispatchObservation(sequence, hash, payload, candidate.Claim.ID, candidate.Claim.ExecutionID)
			if e != nil {
				rows.Close()
				return errDispatch
			}
			if report.Phase != "ended" {
				continue
			}
			candidates = append(candidates, candidate)
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return errDispatch
		}
		for _, candidate := range candidates {
			c := candidate.Claim
			if e = loadAdmission(ctx, tx, &c); e != nil {
				return errDispatch
			}
			current, e := s.checkedClaim(ctx, tx, c, now)
			if e != nil {
				return errDispatch
			}
			if !validID(candidate.Identity) {
				return errDispatch
			}
			candidate.Claim = current
			result = append(result, candidate)
		}
		return nil
	})
	if e != nil {
		return nil, errDispatch
	}
	return result, nil
}

var errAgentManifest = errors.New("agent completion requires verified manifest evidence")

// AgentManifestEvidence is the completion owner's read-only native proof that
// the committed data point matched the source launcher's manifest snapshot of
// the same execution exactly. It is checked again inside the resolving
// transaction; it carries no authority of its own.
type AgentManifestEvidence struct {
	ManifestSnapshotID string
	ManifestDigest     string
	DataSnapshotID     string
	DataDigest         string
	Entries            uint64
}

func (e AgentManifestEvidence) valid(reference string) bool {
	return validFingerprint(e.ManifestSnapshotID) && validFingerprint(e.ManifestDigest) && validFingerprint(e.DataSnapshotID) && validFingerprint(e.DataDigest) && e.DataSnapshotID == reference && e.ManifestSnapshotID != e.DataSnapshotID && e.Entries <= 1<<20
}
