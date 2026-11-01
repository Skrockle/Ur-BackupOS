package state

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestRestorePermanentRejectionRequiresDurableDigestBinding(t *testing.T) {
	s, _ := testStore(t)
	seed(t, s)
	ctx := context.Background()
	now := time.Now().UTC()
	if err := s.Enqueue(ctx, Job{ID: "a-rejected", PolicyID: "daily", Kind: "restore"}); err != nil {
		t.Fatal(err)
	}
	c := mustClaim(t, s, now)
	if err := s.Resolve(ctx, c, now, Outcome{JobID: c.ID, ExecutionID: c.ExecutionID, Status: RejectedBeforeStart, Quiescent: true, NotStarted: true}); err == nil {
		t.Fatal("unbound permanent rejection accepted")
	}
	if _, err := s.InspectClaim(ctx, c, now); err != nil {
		t.Fatal("unbound rejection lost claim/locks", err)
	}
	for _, status := range []OutcomeStatus{Unknown, Absent, Committed} {
		o := Outcome{JobID: c.ID, ExecutionID: c.ExecutionID, Status: status, Quiescent: true, RejectionDigest: strings.Repeat("a", 64)}
		if status == Committed {
			o.Reference = "point"
		}
		if err := s.Resolve(ctx, c, now, o); err == nil {
			t.Fatal("rejection ledger bound to another outcome")
		}
		if _, err := s.InspectClaim(ctx, c, now); err != nil {
			t.Fatal("wrong-outcome digest changed claim", err)
		}
	}
}

func TestRestorePermanentPrestartRejectionEndsFirstAttemptAndSurvivesReopen(t *testing.T) {
	s, dir := testStore(t)
	seed(t, s)
	ctx := context.Background()
	now := time.Now().UTC()
	if err := s.Enqueue(ctx, Job{ID: "a-rejected", PolicyID: "daily", Kind: "restore"}); err != nil {
		t.Fatal(err)
	}
	c := mustClaim(t, s, now)
	if c.ID != "a-rejected" {
		t.Fatal("wrong claim")
	}
	o := Outcome{JobID: c.ID, ExecutionID: c.ExecutionID, Status: OutcomeStatus("rejected-before-start"), Quiescent: true, NotStarted: true, RejectionDigest: strings.Repeat("a", 64)}
	if err := s.Resolve(ctx, c, now, o); err != nil {
		t.Fatal("permanent prestart rejection must finish rather than defer", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	jobs, err := reopened.Inventory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, job := range jobs {
		if job.ID == c.ID {
			found = true
			if job.State != "failed" || job.Attempt != 1 || job.ExecutionID != c.ExecutionID || job.Token != "" || job.Reference != "" || job.Epoch != "" {
				t.Fatal("permanent rejection state lost", job)
			}
		}
	}
	if !found {
		t.Fatal("rejected job missing")
	}
	if digest, err := reopened.RestoreRejectionDigest(ctx, c); err != nil || digest != o.RejectionDigest {
		t.Fatal("durable rejection digest lost", err)
	}
	ledger, err := reopened.RestoreRejectionInventory(ctx)
	if err != nil || len(ledger) != 1 || ledger[0].JobID != c.ID || ledger[0].PolicyID != c.PolicyID || ledger[0].ExecutionID != c.ExecutionID || ledger[0].Digest != o.RejectionDigest {
		t.Fatal("bounded rejection inventory lost binding", err)
	}
	wrong := c
	wrong.ExecutionID = strings.Repeat("b", 32)
	if _, err := reopened.RestoreRejectionDigest(ctx, wrong); err == nil {
		t.Fatal("foreign execution read rejection binding")
	}
	var locks int
	if err := reopened.db.QueryRow("SELECT count(*) FROM job_locks WHERE job_id=?", c.ID).Scan(&locks); err != nil || locks != 0 {
		t.Fatal("rejected job locks retained", err)
	}
	if next := mustClaim(t, reopened, now.Add(time.Second)); next.ID == c.ID {
		t.Fatal("permanent rejection retried")
	}
}

func TestRestorePrestartRejectionRefusesIncompleteProofAndStaleClaims(t *testing.T) {
	for _, mode := range []string{"not-quiet", "not-started-missing", "reference", "job", "execution", "token", "kind", "actual-backup", "expired", "missing-digest", "invalid-digest"} {
		t.Run(mode, func(t *testing.T) {
			s, _ := testStore(t)
			seed(t, s)
			ctx := context.Background()
			now := time.Now().UTC()
			if mode != "actual-backup" {
				if err := s.Enqueue(ctx, Job{ID: "a-rejected", PolicyID: "daily", Kind: "restore"}); err != nil {
					t.Fatal(err)
				}
			}
			c := mustClaim(t, s, now)
			o := Outcome{JobID: c.ID, ExecutionID: c.ExecutionID, Status: RejectedBeforeStart, Quiescent: true, NotStarted: true, RejectionDigest: strings.Repeat("a", 64)}
			switch mode {
			case "not-quiet":
				o.Quiescent = false
			case "not-started-missing":
				o.NotStarted = false
			case "reference":
				o.Reference = "false-point"
			case "job":
				o.JobID = "other"
			case "execution":
				o.ExecutionID = "other"
			case "token":
				c.Token = "invalid"
			case "kind":
				c.Kind = "backup"
			case "expired":
				now = now.Add(2 * time.Minute)
			case "missing-digest":
				o.RejectionDigest = ""
			case "invalid-digest":
				o.RejectionDigest = "not-a-proof"
			}
			before, err := s.Inventory(ctx)
			if err != nil {
				t.Fatal(err)
			}
			var locks int
			if err := s.db.QueryRow("SELECT count(*) FROM job_locks").Scan(&locks); err != nil || locks == 0 {
				t.Fatal("missing claim locks", err)
			}
			if err := s.Resolve(ctx, c, now, o); err == nil {
				t.Fatal("invalid rejection accepted")
			}
			after, err := s.Inventory(ctx)
			var retained int
			if err != nil || !reflect.DeepEqual(before, after) {
				t.Fatal("rejected proof mutated jobs", err)
			}
			if err := s.db.QueryRow("SELECT count(*) FROM job_locks").Scan(&retained); err != nil || retained != locks {
				t.Fatal("invalid rejection released locks", err)
			}
		})
	}
}

func TestRestorePrestartRejectionCannotEraseKnownCommit(t *testing.T) {
	s, _ := testStore(t)
	seed(t, s)
	ctx := context.Background()
	now := time.Now().UTC()
	if err := s.Enqueue(ctx, Job{ID: "a-rejected", PolicyID: "daily", Kind: "restore"}); err != nil {
		t.Fatal(err)
	}
	c := mustClaim(t, s, now)
	if err := s.Resolve(ctx, c, now, Outcome{JobID: c.ID, ExecutionID: c.ExecutionID, Status: Committed, Reference: "known-point"}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(6 * time.Second)
	c = mustClaim(t, s, now)
	if !c.Reconciling || c.Reference != "known-point" {
		t.Fatal("known commit missing")
	}
	if err := s.Resolve(ctx, c, now, Outcome{JobID: c.ID, ExecutionID: c.ExecutionID, Status: RejectedBeforeStart, Quiescent: true, NotStarted: true, RejectionDigest: strings.Repeat("a", 64)}); err == nil {
		t.Fatal("prestart refusal erased known commit")
	}
	if _, err := s.InspectClaim(ctx, c, now); err != nil {
		t.Fatal("known commit claim/locks changed", err)
	}
}

func TestRestorePrestartRejectionRollsBackUnlockWithFailedStateWrite(t *testing.T) {
	s, _ := testStore(t)
	seed(t, s)
	ctx := context.Background()
	now := time.Now().UTC()
	if err := s.Enqueue(ctx, Job{ID: "a-rejected", PolicyID: "daily", Kind: "restore"}); err != nil {
		t.Fatal(err)
	}
	c := mustClaim(t, s, now)
	if _, err := s.db.Exec("CREATE TRIGGER test_reject_abort BEFORE UPDATE ON job_runs WHEN NEW.state='failed' BEGIN SELECT RAISE(ABORT,'synthetic transaction failure'); END"); err != nil {
		t.Fatal(err)
	}
	o := Outcome{JobID: c.ID, ExecutionID: c.ExecutionID, Status: RejectedBeforeStart, Quiescent: true, NotStarted: true, RejectionDigest: strings.Repeat("a", 64)}
	if err := s.Resolve(ctx, c, now, o); err == nil {
		t.Fatal("failed rejection transaction hidden")
	}
	if _, err := s.InspectClaim(ctx, c, now); err != nil {
		t.Fatal("failed rejection lost claim/locks", err)
	}
	var count int
	if err := s.db.QueryRow("SELECT count(*) FROM restore_rejections").Scan(&count); err != nil || count != 0 {
		t.Fatal("failed transaction retained rejection ledger", err)
	}
	if _, err := s.db.Exec("DROP TRIGGER test_reject_abort"); err != nil {
		t.Fatal(err)
	}
	if err := s.Resolve(ctx, c, now, o); err != nil {
		t.Fatal(err)
	}
}
