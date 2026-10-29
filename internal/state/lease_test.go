package state

import (
	"context"
	"testing"
	"time"
)

func TestRenewClaimKeepsOwnershipBeyondOriginalLease(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	seed(t, s)
	ctx := context.Background()
	now := time.Now().UTC()
	c, e := s.ClaimNext(ctx, now, 1, time.Second)
	if e != nil {
		t.Fatal(e)
	}
	until, e := s.RenewClaim(ctx, c, now.Add(800*time.Millisecond), 2*time.Second)
	if e != nil || !until.Equal(now.Add(2800*time.Millisecond)) {
		t.Fatal("renewal failed", until, e)
	}
	if _, e = s.ClaimNext(ctx, now.Add(1500*time.Millisecond), 1, time.Second); e != ErrNoJob {
		t.Fatal("renewed execution reclaimed", e)
	}
	inv, _ := s.Inventory(ctx)
	if inv[0].Token != c.Token || inv[0].ExecutionID != c.ExecutionID || inv[0].Attempt != c.Attempt {
		t.Fatal("renewal changed execution identity")
	}
	if e = s.Resolve(ctx, c, now.Add(1600*time.Millisecond), Outcome{JobID: c.ID, ExecutionID: c.ExecutionID, Status: Committed, Reference: "native-commit", Quiescent: true}); e != nil {
		t.Fatal("original claim could not complete after renewal", e)
	}
}
func TestRenewClaimRejectsStaleRecoveryAndMissingProtection(t *testing.T) {
	for _, scenario := range []string{"token", "epoch", "expired", "lock", "recovery", "limits"} {
		t.Run(scenario, func(t *testing.T) {
			s, _, _ := vaultFixture(t)
			ctx := context.Background()
			now := time.Now().UTC()
			c, e := s.ClaimNext(ctx, now, 1, time.Second)
			if e != nil {
				t.Fatal(e)
			}
			at := now.Add(100 * time.Millisecond)
			lease := time.Second
			switch scenario {
			case "token":
				c.Token = "wrong"
			case "epoch":
				c.Epoch = "wrong"
			case "expired":
				at = now.Add(time.Second)
			case "lock":
				s.db.Exec("DELETE FROM job_locks")
			case "recovery":
				s.db.Exec("UPDATE vault_config SET recovery_pending=1")
			case "limits":
				lease = 11 * time.Minute
			}
			if _, e = s.RenewClaim(ctx, c, at, lease); e == nil {
				t.Fatal("unsafe renewal accepted")
			}
			inv, _ := s.Inventory(ctx)
			if len(inv) != 1 || inv[0].State != "running" || !inv[0].LeaseUntil.Equal(now.Add(time.Second)) {
				t.Fatal("failed renewal changed or unlocked job")
			}
		})
	}
}
func TestRenewClaimNeverShortensOrRevivesAfterReopen(t *testing.T) {
	s, dir := testStore(t)
	seed(t, s)
	ctx := context.Background()
	now := time.Now().UTC()
	c, e := s.ClaimNext(ctx, now, 1, time.Minute)
	if e != nil {
		t.Fatal(e)
	}
	until, e := s.RenewClaim(ctx, c, now.Add(time.Second), time.Second)
	if e != nil || !until.Equal(now.Add(time.Minute)) {
		t.Fatal("renewal shortened lease", e)
	}
	s.Close()
	s, e = Open(ctx, dir)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	if _, e = s.RenewClaim(ctx, c, now.Add(2*time.Second), time.Minute); e == nil {
		t.Fatal("old process revived fenced claim")
	}
}

func TestClaimTokenCannotCarryForgedOperationBinding(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	seed(t, s)
	ctx := context.Background()
	now := time.Now().UTC()
	c, e := s.ClaimNext(ctx, now, 1, time.Minute)
	if e != nil {
		t.Fatal(e)
	}
	for _, change := range []func(*Claim){func(c *Claim) { c.PolicyID = "foreign" }, func(c *Claim) { c.Kind = "restore" }, func(c *Claim) { c.ArchiveTargetID = "archive" }, func(c *Claim) { c.Attempt++ }} {
		forged := c
		change(&forged)
		if _, e = s.RenewClaim(ctx, forged, now.Add(time.Second), time.Minute); e == nil {
			t.Fatal("token accepted forged operation binding")
		}
	}
}
