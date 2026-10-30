package state

import (
	"context"
	"testing"
	"time"
)

func TestAgentDispatchIsBoundIdempotentlyWithoutGrantingOutcome(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	seed(t, s)
	ctx := context.Background()
	now := time.Now().UTC()
	cert := testCredential(t, 100, now)
	token, e := s.InviteIdentity(ctx, agentPrincipal(), cert, now)
	if e != nil {
		t.Fatal(e)
	}
	claim, e := s.ClaimNext(ctx, now, 1, time.Minute)
	if e != nil {
		t.Fatal(e)
	}
	if s.BindAgentDispatch(ctx, claim, "agent-1", now) == nil {
		t.Fatal("pending agent dispatched")
	}
	if _, e = s.EnrollIdentity(ctx, token, cert, now); e != nil {
		t.Fatal(e)
	}
	for i := 0; i < 2; i++ {
		if e = s.BindAgentDispatch(ctx, claim, "agent-1", now); e != nil {
			t.Fatal(e)
		}
	}
	var count int
	if e = s.db.QueryRow("SELECT count(*) FROM agent_dispatches").Scan(&count); e != nil || count != 1 {
		t.Fatal("duplicate dispatch", e)
	}
	inventory, e := s.Inventory(ctx)
	if e != nil || inventory[0].State != "running" || inventory[0].Reference != "" {
		t.Fatal("dispatch fabricated completion", e)
	}
	wrong := claim
	wrong.PolicyID = "foreign"
	if s.BindAgentDispatch(ctx, wrong, "agent-1", now) == nil {
		t.Fatal("forged claim dispatched")
	}
	if s.BindAgentDispatch(ctx, claim, "agent-1", now.Add(time.Minute)) == nil {
		t.Fatal("expired claim dispatched")
	}
	if e = s.RevokeIdentity(ctx, "agent-1", now); e != nil {
		t.Fatal(e)
	}
	if s.BindAgentDispatch(ctx, claim, "agent-1", now) == nil {
		t.Fatal("revoked binding replayed")
	}
}
