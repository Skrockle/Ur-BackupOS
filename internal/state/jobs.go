package state

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"time"
	"ur-backupos/internal/load"
)

var ErrNoJob = errors.New("no eligible job")

type Claim struct {
	Job
	Attempt     int
	ExecutionID string
	Token       string
	Epoch       string
	LeaseUntil  time.Time
	Reconciling bool
	Reference   string
	StartBefore time.Time
	// StartBeforeKnown distinguishes legacy unknown admission from known no-limit.
	StartBeforeKnown bool
}

type OutcomeStatus string

const (
	Unknown   OutcomeStatus = "unknown"
	Absent    OutcomeStatus = "absent"
	Committed OutcomeStatus = "committed"
	// RejectedBeforeStart is a permanent, trusted adapter refusal backed by
	// durable proof of no native start. It is never an agent/wire observation.
	RejectedBeforeStart OutcomeStatus = "rejected-before-start"
)

// Outcome is an INTERNAL trusted adapter observation, never a wire report.
// Quiescent means the native operation cannot still change the resource.
type Outcome struct {
	JobID       string
	ExecutionID string
	Status      OutcomeStatus
	Reference   string
	Quiescent   bool
	// NotStarted is a trusted native proof that this attempt never launched.
	NotStarted bool
	// RejectionDigest binds the immutable native refusal, never a backup point.
	RejectionDigest string
	// Stats is what the engine measured for a committed backup: display only,
	// nil when unknown. It never decides about the outcome.
	Stats *BackupStats
	// lastAttempt overrides the attempt after which an absent outcome fails.
	lastAttempt int
}

func randomID() string { b := make([]byte, 16); _, _ = rand.Read(b); return hex.EncodeToString(b) }
func validRandomID(v string) bool {
	b, err := hex.DecodeString(v)
	return err == nil && len(b) == 16 && hex.EncodeToString(b) == v
}
func validTime(t time.Time) bool {
	return !t.Before(time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)) && t.Before(time.Date(2200, 1, 1, 0, 0, 0, 0, time.UTC))
}

// transactionTime bounds one access to the state so that no request waits long.
const transactionTime = 5 * time.Second

type patientKey struct{}

// Patient lets state access under ctx wait as long as ctx itself allows, for a
// caller with its own deadline. The startup check of the plans needs it: there
// the end of the short time would look like damage and stop all jobs. Without a
// deadline in ctx the short time stays.
func Patient(ctx context.Context) context.Context {
	return context.WithValue(ctx, patientKey{}, true)
}

// TransactionTime is how long one access to the state may take under ctx.
func TransactionTime(ctx context.Context) time.Duration {
	if end, ok := ctx.Deadline(); ok && ctx.Value(patientKey{}) != nil {
		return max(time.Until(end), 0)
	}
	return transactionTime
}

func (s *Store) transaction(ctx context.Context, fn func(context.Context, *sql.Tx) error) error {
	ctx, cancel := context.WithTimeout(ctx, TransactionTime(ctx))
	defer cancel()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := s.acquire(ctx); err != nil {
		return err
	}
	defer s.release()
	if s.schema != schemaVersion {
		return errors.New("job schema unavailable")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return errors.New("begin job transaction")
	}
	defer tx.Rollback()
	s.revoking = nil
	if err = fn(ctx, tx); err != nil {
		if errors.Is(err, ErrLedgerFull) {
			s.markFull()
		}
		return err
	}
	if s.full && vaultRoom(ctx, tx, "secret.released", 1) == nil {
		defer s.clearFull()
	}
	if err = tx.Commit(); err != nil {
		return errors.New("job commit not confirmed")
	}
	s.endRevoked()
	return nil
}

func normalizeJob(v Job) (Job, error) {
	if v.Kind == "" {
		v.Kind = "backup"
	}
	if !validID(v.ID) || !validID(v.PolicyID) || (v.State != "" && v.State != "queued") {
		return v, errors.New("invalid queued job")
	}
	switch v.Kind {
	case "backup", "restore", "prune", CatalogJob:
		if v.ArchiveTargetID != "" {
			return v, errors.New("unexpected archive target")
		}
	case "archive":
		if !validID(v.ArchiveTargetID) {
			return v, errors.New("missing archive target")
		}
	default:
		return v, errors.New("unsupported job kind")
	}
	v.State = "queued"
	return v, nil
}

func (s *Store) submit(ctx context.Context, v Job) error {
	if v.Kind == CatalogJob {
		return errCatalogRequest
	}
	v, err := normalizeJob(v)
	if err != nil {
		return err
	}
	return s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := enqueueTx(ctx, tx, v); err != nil {
			return err
		}
		return attachPoolJob(ctx, tx, v, time.Now().UTC())
	})
}

func enqueueTx(ctx context.Context, tx *sql.Tx, v Job) error {
	var policy, kind, target string
	err := tx.QueryRowContext(ctx, "SELECT j.policy_id,r.kind,coalesce(r.archive_target_id,'') FROM jobs j JOIN job_runs r ON j.id=r.job_id WHERE j.id=?", v.ID).Scan(&policy, &kind, &target)
	if err == nil {
		if policy == v.PolicyID && kind == v.Kind && target == v.ArchiveTargetID {
			return nil
		}
		return errors.New("job ID already has different meaning")
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return errors.New("read existing job")
	}
	var count int
	if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM jobs").Scan(&count); err != nil || count >= maxJobs {
		return errors.New("job capacity reached")
	}
	if err = fileRoom(ctx, tx); err != nil {
		return err
	}
	var primary string
	if err = tx.QueryRowContext(ctx, "SELECT target_id FROM policies WHERE id=?", v.PolicyID).Scan(&primary); err != nil {
		return errors.New("job policy unavailable")
	}
	if v.Kind == "archive" && primary == v.ArchiveTargetID {
		return errors.New("archive repositories must differ")
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO jobs(id,policy_id,state) VALUES(?,?,'queued')", v.ID, v.PolicyID); err != nil {
		return errors.New("job insertion rejected")
	}
	var archive any
	if v.ArchiveTargetID != "" {
		archive = v.ArchiveTargetID
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO job_runs(job_id,kind,archive_target_id,state) VALUES(?,?,?,'queued')", v.ID, v.Kind, archive); err != nil {
		return errors.New("execution insertion rejected")
	}
	return nil
}

const claimColumns = `j.id,j.policy_id,r.state,r.kind,coalesce(r.archive_target_id,''),r.attempt,r.execution_id,r.claim_token,r.owner_epoch,r.lease_until,r.backend_ref`

type rowScanner interface{ Scan(...any) error }

func scanClaim(row rowScanner) (Claim, error) {
	var c Claim
	var lease int64
	err := row.Scan(&c.ID, &c.PolicyID, &c.State, &c.Kind, &c.ArchiveTargetID, &c.Attempt, &c.ExecutionID, &c.Token, &c.Epoch, &lease, &c.Reference)
	c.Reconciling = c.State == "reconciling"
	c.LeaseUntil = time.Unix(0, lease).UTC()
	return c, err
}

func resources(ctx context.Context, db schemaReader, c Claim) ([]string, error) {
	var source, target string
	if err := db.QueryRowContext(ctx, "SELECT source_id,target_id FROM policies WHERE id=?", c.PolicyID).Scan(&source, &target); err != nil {
		return nil, err
	}
	result := []string{"source:" + source, "target:" + target}
	if c.Kind == "restore" {
		var available int
		if db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema WHERE type='table' AND name='restore_requests'").Scan(&available) != nil {
			return nil, errRestoreRequest
		}
		if available != 0 {
			var destination string
			err := db.QueryRowContext(ctx, "SELECT destination_id FROM restore_requests WHERE job_id=?", c.ID).Scan(&destination)
			if err == nil {
				result = append(result, "restore:"+destination)
			} else if !errors.Is(err, sql.ErrNoRows) {
				return nil, errRestoreRequest
			}
		}
	}
	if c.ArchiveTargetID != "" {
		if target == c.ArchiveTargetID {
			return nil, errors.New("archive repository equals primary")
		}
		result = append(result, "target:"+c.ArchiveTargetID)
	}
	sort.Strings(result)
	return result, nil
}

// ClaimNext grants inspection rights to unknown executions, not permission to
// repeat them. Only queued claims may execute after a trusted absence check.
func (s *Store) ClaimNext(ctx context.Context, now time.Time, workers int, lease time.Duration) (Claim, error) {
	return s.ClaimNextObserved(ctx, now, workers, lease, load.Sample{})
}
func (s *Store) ClaimNextObserved(ctx context.Context, now time.Time, workers int, lease time.Duration, sample load.Sample) (Claim, error) {
	return s.claimNextObserved(ctx, now, workers, lease, sample, nil)
}

func (s *Store) ClaimNextObservedScoped(ctx context.Context, now time.Time, workers int, lease time.Duration, sample load.Sample, scope ClaimScope) (Claim, error) {
	if err := scope.Validate(); err != nil {
		return Claim{}, err
	}
	scope = scope.Clone()
	return s.claimNextObserved(ctx, now, workers, lease, sample, &scope)
}

func (s *Store) claimNextObserved(ctx context.Context, now time.Time, workers int, lease time.Duration, sample load.Sample, scope *ClaimScope) (Claim, error) {
	if !validTime(now) || workers < 1 || workers > 8 || lease < time.Second || lease > 10*time.Minute {
		return Claim{}, errors.New("invalid claim limits")
	}
	var result Claim
	var gateClosed bool
	var gateErr error
	err := s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var pending int
		if err := tx.QueryRowContext(ctx, "SELECT coalesce(max(recovery_pending),0) FROM vault_config").Scan(&pending); err != nil || pending != 0 {
			return errors.New("recovered jobs require independent security reconciliation")
		}
		if _, err := tx.ExecContext(ctx, "UPDATE job_runs SET state='reconciling',claim_token='',lease_until=0,next_run=0 WHERE state IN ('running','reconciling') AND claim_token!='' AND lease_until<=?", now.UnixNano()); err != nil {
			return err
		}
		// A closed (or unreadable) intake gate hands out no new execution. It is
		// checked inside the transaction, so a claim cannot start after a closer
		// saw ActiveExecutions drained; expired leases above are freed regardless.
		if s.paused.Load() || s.held.Load() || s.blocked.Load() {
			return nil
		}
		if closed, err := IntakeClosed(s.directory); closed || err != nil {
			gateClosed, gateErr = true, err
			return nil
		}
		var active int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM job_runs WHERE state IN ('running','reconciling') AND claim_token!=''").Scan(&active); err != nil {
			return err
		}
		if active >= workers {
			return nil
		}
		rows, err := tx.QueryContext(ctx, "SELECT "+claimColumns+" FROM jobs j JOIN job_runs r ON r.job_id=j.id WHERE r.state IN ('queued','reconciling') AND r.claim_token='' AND r.next_run<=? ORDER BY (r.state='reconciling') DESC,(r.kind='restore') DESC,j.id LIMIT 4096", now.UnixNano())
		if err != nil {
			return err
		}
		var candidates []Claim
		for rows.Next() {
			c, e := scanClaim(rows)
			if e != nil {
				rows.Close()
				return e
			}
			if scope == nil || scope.allows(c) {
				candidates = append(candidates, c)
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		if scope != nil {
			supported := make([]Claim, 0, len(candidates))
			for _, candidate := range candidates {
				allowed, err := scope.allowsRestore(ctx, tx, candidate)
				if err == nil && allowed {
					allowed, err = scope.allowsCatalog(ctx, tx, candidate)
				}
				if err != nil {
					return err
				}
				if allowed {
					supported = append(supported, candidate)
				}
			}
			candidates = supported
		}
		if len(candidates) == 0 {
			return nil
		}
		pools, err := readPools(ctx, tx)
		if err != nil {
			return err
		}
		deferredPolicies := map[string]bool{}
		for _, c := range candidates {
			if !c.Reconciling && c.Kind == "backup" && deferredPolicies[c.PolicyID] {
				continue
			}
			locks, e := resources(ctx, tx, c)
			if e != nil {
				return e
			}
			blocked := false
			for _, resource := range locks {
				var owner string
				e = tx.QueryRowContext(ctx, "SELECT job_id FROM job_locks WHERE resource=?", resource).Scan(&owner)
				if e != nil && !errors.Is(e, sql.ErrNoRows) {
					return e
				}
				if e == nil && owner != c.ID {
					blocked = true
					break
				}
			}
			if blocked {
				continue
			}
			if !c.Reconciling {
				deadline, allowed, e := poolAdmission(ctx, tx, c, now, sample, pools)
				if e != nil {
					return e
				}
				if !allowed {
					if c.Kind == "backup" {
						deferredPolicies[c.PolicyID] = true
					}
					continue
				}
				c.StartBefore = deadline
				c.StartBeforeKnown = true
				if !deadline.IsZero() {
					if _, e = tx.ExecContext(ctx, "UPDATE job_pools SET last_start=? WHERE id=(SELECT pool_id FROM pool_jobs WHERE job_id=?)", now.UnixNano(), c.ID); e != nil {
						return e
					}
				}
				c.ExecutionID = randomID()
				c.Attempt++
				c.State = "running"
				for _, resource := range locks {
					if _, e = tx.ExecContext(ctx, "INSERT INTO job_locks(resource,job_id,execution_id) VALUES(?,?,?)", resource, c.ID, c.ExecutionID); e != nil {
						return e
					}
				}
			}
			if c.Reconciling {
				if e = loadAdmission(ctx, tx, &c); e != nil {
					return e
				}
			}
			c.Token = randomID()
			c.Epoch = s.epoch
			c.LeaseUntil = now.Add(lease)
			if _, e = tx.ExecContext(ctx, "UPDATE job_runs SET state=?,attempt=?,execution_id=?,claim_token=?,owner_epoch=?,lease_until=? WHERE job_id=?", c.State, c.Attempt, c.ExecutionID, c.Token, c.Epoch, c.LeaseUntil.UnixNano(), c.ID); e != nil {
				return e
			}
			if !c.Reconciling {
				if e = writeAdmission(ctx, tx, c); e != nil {
					return e
				}
			}
			result = c
			return nil
		}
		return nil
	})
	if err != nil {
		return Claim{}, err
	}
	if gateClosed && gateErr != nil {
		// Still "no job" for the runner and dispatch (a stray marker must not stop
		// the controller), but the cause stays in the error text.
		return Claim{}, fmt.Errorf("%w: intake gate unreadable: %v", ErrNoJob, gateErr)
	}
	if result.ID == "" {
		return Claim{}, ErrNoJob
	}
	s.noteBegin(result, now)
	return result, nil
}

// Resolve cannot infer success from an exit code or unlock on a lost lease.
func (s *Store) Resolve(ctx context.Context, c Claim, now time.Time, o Outcome) error {
	return s.resolve(ctx, c, now, o, false, nil)
}

// ResolveAgentCompletion is the guarded resolve of the independent agent
// completion owner. It re-reads the authenticated dispatch observation inside
// the resolving transaction and refuses the outcome when the latest durable
// observation reports a failed or reconciling execution, when the dispatch is
// bound to another owner epoch or when its evidence is unreadable. Progress
// observations never grant authority; only negative or missing evidence blocks.
// Store.Resolve stays the shared resolve owner, this variant only adds one
// fail-closed admission before the same atomic job/lock update.
func (s *Store) ResolveAgentCompletion(ctx context.Context, c Claim, now time.Time, o Outcome, evidence AgentManifestEvidence) error {
	if o.Status == Committed && !evidence.valid(o.Reference) {
		return errAgentManifest
	}
	return s.resolve(ctx, c, now, o, true, func(ctx context.Context, tx *sql.Tx, current Claim) error {
		if o.Status != Committed {
			return nil
		}
		// Neither snapshot may already be another job's point: a manifest
		// snapshot is never a restore point, and one data point never
		// completes two executions.
		var used int
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM job_runs WHERE job_id<>? AND backend_ref IN (?,?)", current.ID, evidence.ManifestSnapshotID, evidence.DataSnapshotID).Scan(&used); err != nil || used != 0 {
			return errAgentManifest
		}
		return nil
	})
}

// evidence is an optional owner-specific admission that runs inside the same
// resolving transaction after the claim check. It can only block the update.
func (s *Store) resolve(ctx context.Context, c Claim, now time.Time, o Outcome, agentBarrier bool, evidence func(context.Context, *sql.Tx, Claim) error) error {
	if c.Kind == CatalogJob && o.Status == Committed && !validFingerprint(o.Reference) {
		return errCatalogRequest
	}
	if !validTime(now) || !validID(c.ID) || o.JobID != c.ID || o.ExecutionID != c.ExecutionID {
		return errors.New("invalid outcome identity")
	}
	if o.Status != Unknown && o.Status != Absent && o.Status != Committed && o.Status != RejectedBeforeStart {
		return errors.New("invalid backend observation")
	}
	if o.Status == RejectedBeforeStart && (s.schema < 12 || c.Kind != "restore" || !o.Quiescent || !o.NotStarted || o.Reference != "" || !validFingerprint(o.RejectionDigest)) {
		return errors.New("invalid permanent restore rejection")
	}
	if o.Status != RejectedBeforeStart && o.RejectionDigest != "" {
		return errors.New("rejection evidence on another outcome")
	}
	if o.Status == Committed && !validID(o.Reference) {
		return errors.New("invalid committed reference")
	}
	return s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		current, err := s.checkedClaim(ctx, tx, c, now)
		if err != nil {
			return err
		}
		if agentBarrier {
			if err = checkedAgentCompletionObservation(ctx, tx, current, s.epoch); err != nil {
				return err
			}
		}
		if evidence != nil {
			if err = evidence(ctx, tx, current); err != nil {
				return err
			}
		}
		if current.Reference != "" && (o.Status == Absent || o.Status == RejectedBeforeStart || (o.Status == Committed && o.Reference != current.Reference)) {
			return errors.New("backend observation contradicts known commit; reconciliation blocked")
		}
		if o.Status == RejectedBeforeStart {
			if _, err := tx.ExecContext(ctx, "INSERT INTO restore_rejections(job_id,execution_id,proof_digest) VALUES(?,?,?)", current.ID, current.ExecutionID, o.RejectionDigest); err != nil {
				return err
			}
		}
		state := "reconciling"
		next := now.Add(5 * time.Second).UnixNano()
		execution := current.ExecutionID
		epoch := s.epoch
		ref := current.Reference
		last := 3
		if o.lastAttempt != 0 {
			last = o.lastAttempt
		}
		if o.Status == Committed {
			ref = o.Reference
		}
		if o.Quiescent && o.Status != Unknown {
			if o.Status == Committed {
				state = "succeeded"
				ref = o.Reference
			} else if o.Status == RejectedBeforeStart || current.Attempt >= last {
				state = "failed"
			} else {
				state = "queued"
			}
			if _, err = tx.ExecContext(ctx, "DELETE FROM job_locks WHERE job_id=? AND execution_id=?", c.ID, execution); err != nil {
				return err
			}
			if state == "queued" {
				execution = ""
			}
			epoch = ""
			next = 0
			if state == "queued" {
				next = now.Add(time.Duration(1<<uint(current.Attempt-1)) * time.Second).UnixNano()
			}
		}
		_, err = tx.ExecContext(ctx, "UPDATE job_runs SET state=?,execution_id=?,claim_token='',owner_epoch=?,lease_until=0,next_run=?,backend_ref=? WHERE job_id=?", state, execution, epoch, next, ref, c.ID)
		if err == nil && (state == "succeeded" || state == "failed") {
			_, err = tx.ExecContext(ctx, "INSERT OR IGNORE INTO job_times(job_id,finished) VALUES(?,?)", c.ID, now.UTC().Unix())
		}
		if err == nil && state == "succeeded" {
			err = s.recordBackupStats(ctx, tx, current, o.Stats)
		}
		if err == nil && state == "queued" {
			err = deleteAdmission(ctx, tx, current)
		}
		return err
	})
}

func (s *Store) checkedClaim(ctx context.Context, db schemaReader, c Claim, now time.Time) (Claim, error) {
	current, err := scanClaim(db.QueryRowContext(ctx, "SELECT "+claimColumns+" FROM jobs j JOIN job_runs r ON r.job_id=j.id WHERE j.id=?", c.ID))
	if err != nil || c.PolicyID != current.PolicyID || c.Kind != current.Kind || c.ArchiveTargetID != current.ArchiveTargetID || c.Attempt != current.Attempt || c.Epoch != s.epoch || c.Epoch != current.Epoch || !validRandomID(c.Token) || c.Token != current.Token || c.ExecutionID != current.ExecutionID || !now.Before(current.LeaseUntil) || (current.State != "running" && current.State != "reconciling") {
		return Claim{}, errors.New("stale job claim")
	}
	if err = loadAdmission(ctx, db, &current); err != nil {
		return Claim{}, err
	}
	if c.StartBeforeKnown != current.StartBeforeKnown || !c.StartBefore.Equal(current.StartBefore) || (current.State == "running" && !current.StartBeforeKnown) {
		return Claim{}, errAdmission
	}
	locks, err := resources(ctx, db, current)
	if err != nil {
		return Claim{}, err
	}
	for _, resource := range locks {
		var job, execution string
		if err = db.QueryRowContext(ctx, "SELECT job_id,execution_id FROM job_locks WHERE resource=?", resource).Scan(&job, &execution); err != nil || job != current.ID || execution != current.ExecutionID {
			return Claim{}, errors.New("job protection unavailable")
		}
	}
	return current, nil
}

func validateJobs(ctx context.Context, db schemaReader) error {
	var count, jobs int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM job_runs").Scan(&count); err != nil {
		return err
	}
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM jobs").Scan(&jobs); err != nil || count != jobs {
		return errors.New("incomplete job execution state")
	}
	rows, err := db.QueryContext(ctx, "SELECT "+claimColumns+",r.next_run FROM jobs j JOIN job_runs r ON r.job_id=j.id")
	if err != nil {
		return err
	}
	var claims []Claim
	expected := map[string]string{}
	for rows.Next() {
		var c Claim
		var lease, next int64
		var ref string
		err = rows.Scan(&c.ID, &c.PolicyID, &c.State, &c.Kind, &c.ArchiveTargetID, &c.Attempt, &c.ExecutionID, &c.Token, &c.Epoch, &lease, &ref, &next)
		if err != nil {
			break
		}
		active := c.State == "running" || c.State == "reconciling"
		if active {
			if c.Attempt < 1 || !validRandomID(c.ExecutionID) || !validRandomID(c.Epoch) || ((c.Token == "") != (lease == 0)) || (c.Token != "" && !validRandomID(c.Token)) || (c.State == "running" && c.Token == "") || (ref != "" && !validID(ref)) {
				err = errors.New("invalid active job state")
				break
			}
			claims = append(claims, c)
		} else if (c.State == "queued" && c.ExecutionID != "") || (c.State != "queued" && !validRandomID(c.ExecutionID)) || c.Token != "" || c.Epoch != "" || lease != 0 || (c.State == "succeeded" && !validID(ref)) || (c.State != "succeeded" && ref != "") || (c.State == "queued" && c.Attempt >= 3) || ((c.State == "failed" || c.State == "succeeded") && (c.Attempt == 0 || next != 0)) {
			err = errors.New("invalid inactive job state")
			break
		}
	}
	rowErr := rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	if rowErr != nil {
		return rowErr
	}
	for _, c := range claims {
		locks, e := resources(ctx, db, c)
		if e != nil {
			return e
		}
		for _, resource := range locks {
			if _, exists := expected[resource]; exists {
				return errors.New("overlapping active jobs")
			}
			expected[resource] = c.ID + ":" + c.ExecutionID
		}
	}
	rows, err = db.QueryContext(ctx, "SELECT resource,job_id,execution_id FROM job_locks LIMIT 12289")
	if err != nil {
		return err
	}
	for rows.Next() {
		var resource, job, execution string
		if err = rows.Scan(&resource, &job, &execution); err != nil {
			break
		}
		if expected[resource] != job+":"+execution {
			err = errors.New("unrecognized job lock")
			break
		}
		delete(expected, resource)
	}
	rowErr = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	if rowErr != nil {
		return rowErr
	}
	if len(expected) != 0 {
		return errors.New("missing active resource lock")
	}
	return validateSchedules(ctx, db)
}

// Inventory supplies persisted identities to the trusted startup reconciler.
// It conveys no authority to run an operation or delete backend content.
func (s *Store) Inventory(ctx context.Context) ([]Claim, error) {
	return s.claims(ctx, "ORDER BY j.id LIMIT ?", maxJobs)
}

// JobRecord is one entry of Inventory. Reading all jobs to find one takes half
// a second after ten years, once for every finished restore.
func (s *Store) JobRecord(ctx context.Context, id string) (Claim, bool, error) {
	found, err := s.claims(ctx, "WHERE j.id=?", id)
	if err != nil || len(found) != 1 {
		return Claim{}, false, err
	}
	return found[0], true, nil
}

func (s *Store) claims(ctx context.Context, which string, arg any) ([]Claim, error) {
	var result []Claim
	err := s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		// One query for all: asking for the admission of every job on its own
		// took more than half of the time.
		rows, err := tx.QueryContext(ctx, "SELECT "+claimColumns+",a.job_id IS NOT NULL,a.start_before FROM jobs j JOIN job_runs r ON j.id=r.job_id LEFT JOIN execution_admissions a ON a.job_id=r.job_id AND a.execution_id=r.execution_id "+which, arg)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var c Claim
			var lease int64
			var admitted bool
			var deadline sql.NullInt64
			if err = rows.Scan(&c.ID, &c.PolicyID, &c.State, &c.Kind, &c.ArchiveTargetID, &c.Attempt, &c.ExecutionID, &c.Token, &c.Epoch, &lease, &c.Reference, &admitted, &deadline); err != nil {
				return err
			}
			c.LeaseUntil = time.Unix(0, lease).UTC()
			c.Reconciling = c.State == "reconciling"
			if c.ExecutionID != "" {
				if !admitted {
					return errAdmission
				}
				if err = setAdmission(&c, deadline); err != nil {
					return err
				}
			}
			result = append(result, c)
		}
		return rows.Err()
	})
	return result, err
}
