package state

import (
	"context"
	"testing"
	"time"
)

func TestAdmissionDeadlineSurvivesFreshClaimInspection(t *testing.T) {
	s, _, _ := vaultFixture(t)
	defer s.Close()
	ctx := context.Background()
	now := time.Date(2026, 10, 30, 2, 0, 0, 0, time.UTC)
	if err := s.createJobPoolAt(ctx, LocalVaultCaller(), testPool(), now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	c, err := s.ClaimNextObserved(ctx, now, 2, time.Minute, poolSample(now))
	if err != nil {
		t.Fatal(err)
	}
	fresh, err := s.InspectClaim(ctx, c, now.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if fresh.StartBefore.IsZero() || !fresh.StartBefore.Equal(c.StartBefore) {
		t.Fatal("durable claim inspection lost admitted start deadline")
	}
}

func admissionFixture(t *testing.T, now time.Time) (*Store, string, Claim) {
	t.Helper()
	s, dir, _ := vaultFixture(t)
	t.Cleanup(func() { s.Close() })
	p := testPool()
	if err := s.createJobPoolAt(context.Background(), LocalVaultCaller(), p, now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	c, err := s.ClaimNextObserved(context.Background(), now, 2, 10*time.Minute, poolSample(now))
	if err != nil {
		t.Fatal(err)
	}
	return s, dir, c
}
func TestAdmissionLeaseInventoryTamperAndFuturePoolWindow(t *testing.T) {
	now := time.Date(2026, 10, 30, 2, 0, 0, 0, time.UTC)
	s, _, c := admissionFixture(t, now)
	ctx := context.Background()
	if !c.StartBeforeKnown {
		t.Fatal("new admission unknown")
	}
	for _, change := range []func(*Claim){func(c *Claim) { c.StartBefore = time.Time{} }, func(c *Claim) { c.StartBefore = c.StartBefore.Add(24 * time.Hour) }, func(c *Claim) { c.StartBeforeKnown = false }} {
		bad := c
		change(&bad)
		if _, err := s.InspectClaim(ctx, bad, now); err == nil {
			t.Fatal("forged admission inspected")
		}
		if _, err := s.RenewClaim(ctx, bad, now, time.Minute); err == nil {
			t.Fatal("forged admission renewed")
		}
		if _, err := s.ExecutionPermitted(ctx, bad, now, poolSample(now)); err == nil {
			t.Fatal("forged admission launched")
		}
	}
	// Keep the same legitimate running job alive across a later daily window.
	// Lease renewal is allowed; it must never renew the original start window.
	for at := now.Add(9 * time.Minute); at.Before(now.Add(24 * time.Hour)); at = at.Add(9 * time.Minute) {
		if _, err := s.RenewClaim(ctx, c, at, 10*time.Minute); err != nil {
			t.Fatal(err)
		}
	}
	later := now.Add(24 * time.Hour)
	permitted, err := s.ExecutionPermitted(ctx, c, later, poolSample(later))
	if err != nil || permitted {
		t.Fatal("later pool window revived original start right", err)
	}
	fresh, err := s.InspectClaim(ctx, c, later)
	if err != nil || !fresh.StartBeforeKnown || !fresh.StartBefore.Equal(c.StartBefore) {
		t.Fatal("renewal changed admission", err)
	}
	inventory, err := s.Inventory(ctx)
	if err != nil || len(inventory) != 1 || !inventory[0].StartBefore.Equal(c.StartBefore) || !inventory[0].StartBeforeKnown {
		t.Fatal("inventory lost admission", err)
	}
}
func TestAdmissionSurvivesRestartAndRepeatedSafeDeferral(t *testing.T) {
	now := time.Date(2026, 10, 30, 2, 0, 0, 0, time.UTC)
	s, dir, c := admissionFixture(t, now)
	ctx := context.Background()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	inv, err := reopened.Inventory(ctx)
	if err != nil || len(inv) != 1 || !inv[0].Reconciling || !inv[0].StartBefore.Equal(c.StartBefore) || !inv[0].StartBeforeKnown {
		t.Fatal("restart changed admission", err)
	}
	c, err = reopened.ClaimNext(ctx, now, 2, time.Minute)
	if err != nil || !c.Reconciling || !c.StartBeforeKnown {
		t.Fatal("reconciliation lost admission", err)
	}
	if err = reopened.Resolve(ctx, c, now, Outcome{JobID: c.ID, ExecutionID: c.ExecutionID, Status: Absent, Quiescent: true}); err != nil {
		t.Fatal(err)
	}
	previous := c.ExecutionID
	for i := 1; i <= 20; i++ {
		at := now.Add(time.Duration(i) * 25 * time.Second)
		c, err = reopened.ClaimNextObserved(ctx, at, 2, time.Minute, poolSample(at))
		if err != nil {
			t.Fatal(err)
		}
		if c.ExecutionID == previous || c.Reconciling || !c.StartBeforeKnown || c.Attempt != 2 {
			t.Fatal("invalid new admission")
		}
		previous = c.ExecutionID
		if err = reopened.DeferUnstarted(ctx, c, at, Outcome{JobID: c.ID, ExecutionID: c.ExecutionID, Status: Absent, Quiescent: true, NotStarted: true}); err != nil {
			t.Fatal(err)
		}
		var count int
		if err = reopened.db.QueryRow("SELECT count(*) FROM execution_admissions").Scan(&count); err != nil || count != 0 {
			t.Fatal("safe deferral grew admission history", err)
		}
	}
}

func TestAdmissionWriteFailureRollsBackClaimPoolAndLocks(t *testing.T) {
	s, _, _ := vaultFixture(t)
	defer s.Close()
	ctx := context.Background()
	now := time.Date(2026, 10, 30, 2, 0, 0, 0, time.UTC)
	if err := s.createJobPoolAt(ctx, LocalVaultCaller(), testPool(), now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("DROP TABLE execution_admissions"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ClaimNextObserved(ctx, now, 2, time.Minute, poolSample(now)); err == nil {
		t.Fatal("claim survived failed durable admission")
	}
	var status, execution string
	var attempt, locks int
	var last int64
	if err := s.db.QueryRow("SELECT state,attempt,execution_id FROM job_runs").Scan(&status, &attempt, &execution); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow("SELECT count(*) FROM job_locks").Scan(&locks); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow("SELECT last_start FROM job_pools").Scan(&last); err != nil {
		t.Fatal(err)
	}
	if status != "queued" || attempt != 0 || execution != "" || locks != 0 || last != 0 {
		t.Fatal("partial admission escaped rollback")
	}
}

func TestAdmissionMissingOrForeignRecordBlocksLiveClaim(t *testing.T) {
	for _, tamper := range []string{"DELETE FROM execution_admissions", "UPDATE execution_admissions SET execution_id='ffffffffffffffffffffffffffffffff'", "UPDATE execution_admissions SET start_before=NULL", "UPDATE execution_admissions SET start_before=1"} {
		t.Run(tamper, func(t *testing.T) {
			now := time.Date(2026, 10, 30, 2, 0, 0, 0, time.UTC)
			s, _, c := admissionFixture(t, now)
			if _, err := s.db.Exec(tamper); err != nil {
				t.Fatal(err)
			}
			if _, err := s.InspectClaim(context.Background(), c, now); err == nil {
				t.Fatal("corrupt admission inspected")
			}
			if _, err := s.RenewClaim(context.Background(), c, now, time.Minute); err == nil {
				t.Fatal("corrupt admission renewed")
			}
			var locks int
			if err := s.db.QueryRow("SELECT count(*) FROM job_locks").Scan(&locks); err != nil || locks != 2 {
				t.Fatal("corrupt admission released protection", err)
			}
		})
	}
}
