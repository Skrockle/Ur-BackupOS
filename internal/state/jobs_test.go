package state

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func mustClaim(t *testing.T, s *Store, now time.Time) Claim {
	t.Helper()
	c, err := s.ClaimNext(context.Background(), now, 8, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestEveryJobKindSharesResourceProtection(t *testing.T) {
	for _, first := range []string{"backup", "archive", "restore", "prune"} {
		for _, second := range []string{"backup", "archive", "restore", "prune"} {
			t.Run(first+"-"+second, func(t *testing.T) {
				s, _ := testStore(t)
				seed(t, s)
				ctx := context.Background()
				now := time.Now().UTC()
				if err := s.CreateTarget(ctx, Target{ID: "usb", Kind: "usb"}); err != nil {
					t.Fatal(err)
				}
				a := Job{ID: "a", PolicyID: "daily", Kind: first}
				if first == "archive" {
					a.ArchiveTargetID = "usb"
				}
				// The seed is unrelated to the type matrix and stays blocked by the first.
				if err := s.Enqueue(ctx, a); err != nil {
					t.Fatal(err)
				}
				c := mustClaim(t, s, now)
				if c.ID != "a" {
					t.Fatal("wrong first job")
				}
				b := Job{ID: "b", PolicyID: "daily", Kind: second}
				if second == "archive" {
					b.ArchiveTargetID = "usb"
				}
				if err := s.Enqueue(ctx, b); err != nil {
					t.Fatal(err)
				}
				if _, err := s.ClaimNext(ctx, now, 8, time.Minute); !errors.Is(err, ErrNoJob) {
					t.Fatal("dangerous overlap", err)
				}
			})
		}
	}
}

func TestClaimLimitAndDuplicateAtFullCapacity(t *testing.T) {
	lowLedgers(t)
	s, _ := testStore(t)
	seed(t, s)
	ctx := context.Background()
	now := time.Now().UTC()
	for n := 0; n < 3; n++ {
		id := fmt.Sprintf("independent-%d", n)
		for _, err := range []error{s.CreateSource(ctx, Source{ID: id, Kind: "linux"}), s.CreateTarget(ctx, Target{ID: id, Kind: "local"}), s.CreatePolicy(ctx, Policy{ID: id, SourceID: id, TargetID: id}), s.Enqueue(ctx, Job{ID: id, PolicyID: id})} {
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	for n := 0; n < 2; n++ {
		if _, err := s.ClaimNext(ctx, now, 2, time.Minute); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.ClaimNext(ctx, now, 2, time.Minute); !errors.Is(err, ErrNoJob) {
		t.Fatal("worker cap bypassed")
	}
	if _, err := s.ClaimNext(ctx, now, 9, time.Minute); err == nil {
		t.Fatal("unbounded workers")
	}
	if _, err := s.db.Exec(`WITH RECURSIVE n(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM n WHERE x<4092) INSERT INTO jobs(id,policy_id,state) SELECT 'full-'||x,'daily','queued' FROM n`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("INSERT INTO job_runs(job_id,kind,state) SELECT id,'backup','queued' FROM jobs WHERE id LIKE 'full-%'"); err != nil {
		t.Fatal(err)
	}
	if err := s.Enqueue(ctx, Job{ID: "overflow", PolicyID: "daily"}); err == nil {
		t.Fatal("job cap bypassed")
	}
	if err := s.Enqueue(ctx, Job{ID: "job-1", PolicyID: "daily"}); err != nil {
		t.Fatal("identical delivery failed at full capacity", err)
	}
}

func TestCorruptJobLocksAndReceiptsRejectOpenUnchanged(t *testing.T) {
	for _, tamper := range []string{"DELETE FROM job_locks WHERE resource LIKE 'source:%'", "UPDATE job_locks SET execution_id='ffffffffffffffffffffffffffffffff'", "UPDATE job_runs SET claim_token=''", "UPDATE job_runs SET state='succeeded'", "DELETE FROM execution_admissions; DELETE FROM job_locks; DELETE FROM job_runs"} {
		t.Run(tamper, func(t *testing.T) {
			s, dir := testStore(t)
			seed(t, s)
			mustClaim(t, s, time.Now().UTC())
			if _, err := s.db.Exec(tamper); err != nil {
				t.Fatal(err)
			}
			s.Close()
			before, err := os.ReadFile(filepath.Join(dir, "state.db"))
			if err != nil {
				t.Fatal(err)
			}
			if opened, err := Open(context.Background(), dir); err == nil {
				opened.Close()
				t.Fatal("inconsistent runtime state accepted")
			}
			after, err := os.ReadFile(filepath.Join(dir, "state.db"))
			if err != nil || !reflect.DeepEqual(before, after) {
				t.Fatal("rejected state was repaired/mutated")
			}
		})
	}
}

func TestJobTransactionFailureCannotSplitStateAndLocks(t *testing.T) {
	s, _ := testStore(t)
	seed(t, s)
	ctx := context.Background()
	now := time.Now().UTC()
	fail := `CREATE TRIGGER test_abort BEFORE UPDATE ON job_runs BEGIN SELECT RAISE(ABORT,'synthetic transaction fault'); END`
	if _, err := s.db.Exec(fail); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ClaimNext(ctx, now, 1, time.Minute); err == nil {
		t.Fatal("injected claim failure hidden")
	}
	var locks int
	if err := s.db.QueryRow("SELECT count(*) FROM job_locks").Scan(&locks); err != nil || locks != 0 {
		t.Fatal("failed claim left locks", err)
	}
	if _, err := s.db.Exec("DROP TRIGGER test_abort"); err != nil {
		t.Fatal(err)
	}
	c := mustClaim(t, s, now)
	if _, err := s.db.Exec(fail); err != nil {
		t.Fatal(err)
	}
	o := Outcome{JobID: c.ID, ExecutionID: c.ExecutionID, Status: Committed, Reference: "point", Quiescent: true}
	if err := s.Resolve(ctx, c, now, o); err == nil {
		t.Fatal("injected completion failure hidden")
	}
	if err := s.db.QueryRow("SELECT count(*) FROM job_locks").Scan(&locks); err != nil || locks != 2 {
		t.Fatal("failed completion lost locks", err)
	}
	if _, err := s.db.Exec("DROP TRIGGER test_abort"); err != nil {
		t.Fatal(err)
	}
	if err := s.Resolve(ctx, c, now, o); err != nil {
		t.Fatal(err)
	}
}

func TestPendingCommitIdentitySurvivesReopen(t *testing.T) {
	s, dir := testStore(t)
	seed(t, s)
	ctx := context.Background()
	now := time.Now().UTC()
	c := mustClaim(t, s, now)
	if err := s.Resolve(ctx, c, now, Outcome{JobID: c.ID, ExecutionID: c.ExecutionID, Status: Committed, Reference: "point"}); err != nil {
		t.Fatal(err)
	}
	s.Close()
	reopened, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	recovered := mustClaim(t, reopened, now)
	if recovered.Reference != "point" {
		t.Fatal("pending commit reference not durable")
	}
	if err := reopened.Resolve(ctx, recovered, now, Outcome{JobID: recovered.ID, ExecutionID: recovered.ExecutionID, Status: Absent, Quiescent: true}); err == nil {
		t.Fatal("restart forgot observed commit")
	}
}

func TestJobsIdempotencyLocksAndUnknownOutcome(t *testing.T) {
	s, _ := testStore(t)
	seed(t, s)
	ctx := context.Background()
	now := time.Now().UTC()
	if err := s.Enqueue(ctx, Job{ID: "job-1", PolicyID: "daily"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Enqueue(ctx, Job{ID: "job-1", PolicyID: "daily", Kind: "prune"}); err == nil {
		t.Fatal("changed duplicate accepted")
	}
	c := mustClaim(t, s, now)
	if c.ID != "job-1" || c.Attempt != 1 || c.Reconciling {
		t.Fatalf("bad initial claim: %+v", c)
	}
	if err := s.Enqueue(ctx, Job{ID: "job-2", PolicyID: "daily", Kind: "prune"}); err != nil {
		t.Fatal(err)
	}
	// Expiry permits inspection of the SAME execution, never new execution.
	r := mustClaim(t, s, now.Add(3*time.Minute))
	if !r.Reconciling || r.ExecutionID != c.ExecutionID || r.Token == c.Token {
		t.Fatal("lost execution identity/fence")
	}
	if err := s.Resolve(ctx, c, now.Add(3*time.Minute), Outcome{JobID: c.ID, ExecutionID: c.ExecutionID, Status: Committed, Reference: "point-1", Quiescent: true}); err == nil {
		t.Fatal("stale worker completed")
	}
	if err := s.Resolve(ctx, r, now.Add(3*time.Minute), Outcome{JobID: r.ID, ExecutionID: r.ExecutionID, Status: Committed, Reference: "point-1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ClaimNext(ctx, now.Add(3*time.Minute), 8, time.Minute); !errors.Is(err, ErrNoJob) {
		t.Fatal("non-quiescent receipt unlocked resources", err)
	}
	r = mustClaim(t, s, now.Add(4*time.Minute))
	if err := s.Resolve(ctx, r, now.Add(4*time.Minute), Outcome{JobID: r.ID, ExecutionID: r.ExecutionID, Status: Absent, Quiescent: true}); err == nil {
		t.Fatal("previous commit observation was forgotten")
	}
	if err := s.Resolve(ctx, r, now.Add(4*time.Minute), Outcome{JobID: r.ID, ExecutionID: r.ExecutionID, Status: Committed, Reference: "different-point", Quiescent: true}); err == nil {
		t.Fatal("commit reference changed")
	}
	if err := s.Resolve(ctx, r, now.Add(4*time.Minute), Outcome{JobID: r.ID, ExecutionID: r.ExecutionID, Status: Committed, Reference: "point-1", Quiescent: true}); err != nil {
		t.Fatal(err)
	}
	if next := mustClaim(t, s, now.Add(4*time.Minute)); next.ID != "job-2" {
		t.Fatal("confirmed completion did not unlock")
	}
}

func TestReopenFencesClaimsAndRetainsExecution(t *testing.T) {
	s, dir := testStore(t)
	seed(t, s)
	ctx := context.Background()
	now := time.Now().UTC()
	old := mustClaim(t, s, now)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	c := mustClaim(t, reopened, now)
	if !c.Reconciling || c.ExecutionID != old.ExecutionID || c.Epoch == old.Epoch {
		t.Fatal("restart lost fence or unknown execution")
	}
	receipt := Outcome{JobID: old.ID, ExecutionID: old.ExecutionID, Status: Committed, Reference: "snapshot-1", Quiescent: true}
	if err := reopened.Resolve(ctx, old, now, receipt); err == nil {
		t.Fatal("old epoch accepted")
	}
	if err := reopened.Resolve(ctx, c, now, receipt); err != nil {
		t.Fatal(err)
	}
	snap, err := reopened.Snapshot(ctx)
	if err != nil || snap.Jobs[0].State != "succeeded" {
		t.Fatal("confirmed point lost", err)
	}
}

func TestRetriesBoundedAndWrongReceiptRejected(t *testing.T) {
	s, _ := testStore(t)
	seed(t, s)
	ctx := context.Background()
	now := time.Now().UTC()
	for attempt := 1; attempt <= 3; attempt++ {
		c := mustClaim(t, s, now)
		if c.Attempt != attempt {
			t.Fatal("wrong attempt", c.Attempt)
		}
		if err := s.Resolve(ctx, c, now, Outcome{JobID: "other", ExecutionID: c.ExecutionID, Status: Committed, Reference: "forged", Quiescent: true}); err == nil {
			t.Fatal("foreign receipt accepted")
		}
		if err := s.Resolve(ctx, c, now, Outcome{JobID: c.ID, ExecutionID: c.ExecutionID, Status: Absent, Quiescent: true}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.ClaimNext(ctx, now, 8, time.Minute); !errors.Is(err, ErrNoJob) {
			t.Fatal("retry delay bypassed", err)
		}
		now = now.Add(time.Minute)
	}
	snap, _ := s.Snapshot(ctx)
	if snap.Jobs[0].State != "failed" {
		t.Fatal("retry budget not terminal")
	}
}

func TestArchiveLocksBothTargetsAndRestorePriority(t *testing.T) {
	s, _ := testStore(t)
	seed(t, s)
	ctx := context.Background()
	now := time.Now().UTC()
	for _, err := range []error{s.CreateTarget(ctx, Target{ID: "usb", Kind: "usb"}), s.CreateSource(ctx, Source{ID: "other", Kind: "linux"}), s.CreatePolicy(ctx, Policy{ID: "other", SourceID: "other", TargetID: "usb"}), s.Enqueue(ctx, Job{ID: "restore", PolicyID: "daily", Kind: "restore"})} {
		if err != nil {
			t.Fatal(err)
		}
	}
	c := mustClaim(t, s, now)
	if c.ID != "restore" {
		t.Fatal("restore did not take priority")
	}
	if err := s.Resolve(ctx, c, now, Outcome{JobID: c.ID, ExecutionID: c.ExecutionID, Status: Committed, Reference: "restore-1", Quiescent: true}); err != nil {
		t.Fatal(err)
	}
	c = mustClaim(t, s, now)
	if err := s.Resolve(ctx, c, now, Outcome{JobID: c.ID, ExecutionID: c.ExecutionID, Status: Committed, Reference: "backup-1", Quiescent: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.Enqueue(ctx, Job{ID: "archive", PolicyID: "daily", Kind: "archive", ArchiveTargetID: "usb"}); err != nil {
		t.Fatal(err)
	}
	c = mustClaim(t, s, now)
	if c.ID != "archive" {
		t.Fatal("archive missing")
	}
	if err := s.Enqueue(ctx, Job{ID: "prune", PolicyID: "other", Kind: "prune"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ClaimNext(ctx, now, 8, time.Minute); !errors.Is(err, ErrNoJob) {
		t.Fatal("archive destination not locked", err)
	}
	if err := s.Enqueue(ctx, Job{ID: "bad-archive", PolicyID: "daily", Kind: "archive", ArchiveTargetID: "local-1"}); err == nil {
		t.Fatal("archive to same repository accepted")
	}
	dest := filepath.Join(t.TempDir(), "backup")
	if err := s.Backup(ctx, dest); err != nil {
		t.Fatal(err)
	}
	copy, err := Open(ctx, dest)
	if err != nil {
		t.Fatal(err)
	}
	defer copy.Close()
	if recovered := mustClaim(t, copy, now); !recovered.Reconciling || recovered.ExecutionID != c.ExecutionID {
		t.Fatal("backup copy lost active lock identity")
	}
}
