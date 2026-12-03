package state

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"ur-backupos/internal/agentwire"
)

// agentAbsenceSetup holds one running, dispatched agent execution with an
// optionally pooled (durable start deadline) policy.
type agentAbsenceSetup struct {
	store       *Store
	held        Claim
	fingerprint string
	start       time.Time
	deadline    time.Time
}

func newAgentAbsenceSetup(t *testing.T, pool bool) agentAbsenceSetup {
	t.Helper()
	s, _ := testStore(t)
	seed(t, s)
	ctx := context.Background()
	start := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	if pool {
		p := testPool()
		p.Hour, p.Minute, p.WindowMinutes = start.Hour(), start.Minute(), 5
		if err := s.createJobPoolAt(ctx, LocalVaultCaller(), p, start); err != nil {
			t.Fatal(err)
		}
	}
	credential := testCredential(t, 300, start)
	token, err := s.InviteIdentity(ctx, agentPrincipal(), credential, start)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.EnrollIdentity(ctx, token, credential, start); err != nil {
		t.Fatal(err)
	}
	held, err := s.ClaimNextObserved(ctx, start, 1, 30*time.Second, poolSample(start))
	if err != nil {
		t.Fatal(err)
	}
	if err = s.BindAgentDispatch(ctx, held, agentPrincipal().ID, start); err != nil {
		t.Fatal(err)
	}
	return agentAbsenceSetup{store: s, held: held, fingerprint: credential.Fingerprint(), start: start, deadline: held.StartBefore}
}

// expire drives the productive lease-expiry transition: the dead claim keeps
// its execution identity and attempt and becomes reconciling.
func (f agentAbsenceSetup) expire(t *testing.T, at time.Time) Claim {
	t.Helper()
	c, err := f.store.ClaimNextObserved(context.Background(), at, 1, time.Minute, poolSample(at))
	if err != nil {
		t.Fatal(err)
	}
	if !c.Reconciling || c.ExecutionID != f.held.ExecutionID || c.Attempt != f.held.Attempt {
		t.Fatalf("expiry did not reconcile the execution: %+v", c)
	}
	return c
}

func (f agentAbsenceSetup) record(t *testing.T, c Claim, sequence uint64, phase string) {
	t.Helper()
	report := agentwire.Status{ProtocolVersion: agentwire.Version, JobID: c.ID, ExecutionID: c.ExecutionID, Sequence: sequence, Phase: phase}
	data, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.store.RecordAgentStatus(context.Background(), f.fingerprint, data, f.start); err != nil {
		t.Fatal(err)
	}
}

func agentAbsenceOutcome(c Claim) Outcome {
	return Outcome{JobID: c.ID, ExecutionID: c.ExecutionID, Status: Absent, Quiescent: true}
}

func (f agentAbsenceSetup) job(t *testing.T, id string) Job {
	t.Helper()
	snapshot, err := f.store.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, job := range snapshot.Jobs {
		if job.ID == id {
			return job
		}
	}
	t.Fatalf("job %s missing", id)
	return Job{}
}

func (f agentAbsenceSetup) count(t *testing.T, query string, args ...any) int {
	t.Helper()
	var n int
	if err := f.store.db.QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestAgentAbsenceResolveFencesWithoutDurableAbsenceEvidence(t *testing.T) {
	ctx := context.Background()
	const quiet = time.Hour
	t.Run("running claim", func(t *testing.T) {
		f := newAgentAbsenceSetup(t, false)
		if err := f.store.ResolveAgentAbsence(ctx, f.held, f.start, quiet, agentAbsenceOutcome(f.held)); err == nil {
			t.Fatal("safe retry accepted a running claim")
		}
		if job := f.job(t, f.held.ID); job.State != "running" {
			t.Fatalf("running claim released: %s", job.State)
		}
	})
	t.Run("known unrestricted start window", func(t *testing.T) {
		f := newAgentAbsenceSetup(t, false)
		at := f.start.Add(31 * time.Second)
		c := f.expire(t, at)
		if err := f.store.ResolveAgentAbsence(ctx, c, at.Add(2*time.Hour), quiet, agentAbsenceOutcome(c)); err == nil {
			t.Fatal("safe retry accepted a known unrestricted start window")
		}
		if job := f.job(t, c.ID); job.State != "reconciling" {
			t.Fatalf("unbounded start window released the execution: %s", job.State)
		}
	})
	t.Run("start window still open", func(t *testing.T) {
		f := newAgentAbsenceSetup(t, true)
		at := f.start.Add(31 * time.Second)
		if !at.Before(f.deadline) {
			t.Fatalf("fixture deadline is not open: %s", f.deadline)
		}
		c := f.expire(t, at)
		if err := f.store.ResolveAgentAbsence(ctx, c, at, quiet, agentAbsenceOutcome(c)); err == nil {
			t.Fatal("safe retry accepted an open start window")
		}
		if job := f.job(t, c.ID); job.State != "reconciling" {
			t.Fatalf("open start window released the execution: %s", job.State)
		}
	})
	t.Run("quiet bound not elapsed", func(t *testing.T) {
		f := newAgentAbsenceSetup(t, true)
		at := f.deadline.Add(time.Minute)
		c := f.expire(t, at)
		if err := f.store.ResolveAgentAbsence(ctx, c, at, quiet, agentAbsenceOutcome(c)); err == nil {
			t.Fatal("safe retry ignored the quiet bound")
		}
		if job := f.job(t, c.ID); job.State != "reconciling" {
			t.Fatalf("premature safe retry released the execution: %s", job.State)
		}
	})
	// With a closed window and elapsed quiet the observation alone decides: any
	// recorded report, progress or end, blocks the absence assertion.
	for _, phase := range []string{"scanning", "ended"} {
		t.Run("recorded "+phase+" observation", func(t *testing.T) {
			f := newAgentAbsenceSetup(t, true)
			f.record(t, f.held, 1, phase)
			at := f.deadline.Add(2 * time.Hour)
			c := f.expire(t, at)
			if err := f.store.ResolveAgentAbsence(ctx, c, at, quiet, agentAbsenceOutcome(c)); err == nil {
				t.Fatal("safe retry ignored a recorded observation")
			}
			if job := f.job(t, c.ID); job.State != "reconciling" {
				t.Fatalf("observed execution released: %s", job.State)
			}
			if n := f.count(t, "SELECT count(*) FROM job_locks WHERE job_id=?", c.ID); n == 0 {
				t.Fatal("observed execution lost its resource locks")
			}
		})
	}
}

// A released repository secret means the agent could have written to the
// repository: silence after a release is no absence evidence.
func TestAgentAbsenceResolveFencesAfterReleasedSecret(t *testing.T) {
	ctx := context.Background()
	f := newAgentAbsenceSetup(t, true)
	if _, err := f.store.db.ExecContext(ctx, "INSERT INTO vault_events(occurred,actor,subject,job_id,action,accepted) VALUES(?,?,?,?,?,?)", f.start.Unix(), agentPrincipal().ID, "repository-password", f.held.ID, "secret.released", true); err != nil {
		t.Fatal(err)
	}
	at := f.deadline.Add(2 * time.Hour)
	c := f.expire(t, at)
	if err := f.store.ResolveAgentAbsence(ctx, c, at, time.Hour, agentAbsenceOutcome(c)); err == nil {
		t.Fatal("safe retry ignored a released repository secret")
	}
	if job := f.job(t, c.ID); job.State != "reconciling" {
		t.Fatalf("execution with released secret was requeued: %s", job.State)
	}
}

func TestAgentAbsenceResolveRejectsOutcomesOutsideTheAbsenceContract(t *testing.T) {
	ctx := context.Background()
	f := newAgentAbsenceSetup(t, true)
	at := f.deadline.Add(time.Minute)
	c := f.expire(t, at)
	reject := map[string]Outcome{
		"committed":         {JobID: c.ID, ExecutionID: c.ExecutionID, Status: Committed, Reference: "point", Quiescent: true},
		"unknown":           {JobID: c.ID, ExecutionID: c.ExecutionID, Status: Unknown},
		"not quiescent":     {JobID: c.ID, ExecutionID: c.ExecutionID, Status: Absent},
		"reference":         {JobID: c.ID, ExecutionID: c.ExecutionID, Status: Absent, Quiescent: true, Reference: "point"},
		"foreign job":       {JobID: "other", ExecutionID: c.ExecutionID, Status: Absent, Quiescent: true},
		"foreign execution": {JobID: c.ID, ExecutionID: "0123456789abcdef0123456789abcdef", Status: Absent, Quiescent: true},
		"rejection digest":  {JobID: c.ID, ExecutionID: c.ExecutionID, Status: Absent, Quiescent: true, RejectionDigest: "digest"},
	}
	for name, outcome := range reject {
		if err := f.store.ResolveAgentAbsence(ctx, c, at, 0, outcome); err == nil {
			t.Fatalf("%s outcome accepted", name)
		}
	}
	if job := f.job(t, c.ID); job.State != "reconciling" {
		t.Fatalf("rejected outcomes changed the job: %s", job.State)
	}
}

func TestAgentAbsenceResolveRequeuesClosedWindowWithoutObservation(t *testing.T) {
	ctx := context.Background()
	f := newAgentAbsenceSetup(t, true)
	at := f.deadline.Add(2 * time.Hour)
	c := f.expire(t, at)
	if err := f.store.ResolveAgentAbsence(ctx, c, at, time.Hour, agentAbsenceOutcome(c)); err != nil {
		t.Fatal(err)
	}
	job := f.job(t, c.ID)
	if job.State != "queued" {
		t.Fatalf("safe retry did not requeue: %s", job.State)
	}
	inventory, err := f.store.Inventory(ctx)
	if err != nil || len(inventory) != 1 {
		t.Fatal(err, inventory)
	}
	if inventory[0].Attempt != c.Attempt || inventory[0].ExecutionID != "" || inventory[0].Token != "" {
		t.Fatalf("safe retry did not preserve the attempt and clear the execution: %+v", inventory[0])
	}
	if n := f.count(t, "SELECT count(*) FROM job_locks WHERE job_id=?", c.ID); n != 0 {
		t.Fatalf("safe retry kept resource locks: %d", n)
	}
	if n := f.count(t, "SELECT count(*) FROM execution_admissions WHERE job_id=?", c.ID); n != 0 {
		t.Fatalf("safe retry kept the admission: %d", n)
	}
	// The requeued job can never re-use the killed execution identity.
	if err := f.store.BindAgentDispatch(ctx, c, agentPrincipal().ID, at.Add(time.Second)); err == nil {
		t.Fatal("safe retried claim was bound again")
	}
	// A repeated guard call is a stale claim, not a second transition.
	if err := f.store.ResolveAgentAbsence(ctx, c, at, time.Hour, agentAbsenceOutcome(c)); err == nil {
		t.Fatal("stale safe retry accepted")
	}
}
