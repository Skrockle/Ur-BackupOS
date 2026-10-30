package state

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestAgentOffersExposeOnlyBoundLiveMetadata(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	seed(t, s)
	ctx := context.Background()
	now := time.Now().UTC()
	cert := testCredential(t, 130, now)
	token, e := s.InviteIdentity(ctx, agentPrincipal(), cert, now)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.AgentOffers(ctx, cert.Fingerprint(), now); e == nil {
		t.Fatal("pending agent polled offers")
	}
	if _, e = s.EnrollIdentity(ctx, token, cert, now); e != nil {
		t.Fatal(e)
	}
	c, e := s.ClaimNext(ctx, now, 1, time.Minute)
	if e != nil {
		t.Fatal(e)
	}
	offers, e := s.AgentOffers(ctx, cert.Fingerprint(), now)
	if e != nil || len(offers) != 0 {
		t.Fatal("unbound execution offered", e)
	}
	if e = s.BindAgentDispatch(ctx, c, "agent-1", now); e != nil {
		t.Fatal(e)
	}
	offers, e = s.AgentOffers(ctx, cert.Fingerprint(), now)
	if e != nil || len(offers) != 1 || offers[0].JobID != c.ID || offers[0].SourceID != "nas-1" || offers[0].RepositoryID != "local-1" {
		t.Fatal("bound offer missing", e)
	}
	data, e := json.Marshal(offers)
	if e != nil {
		t.Fatal(e)
	}
	for _, secret := range []string{c.Token, c.Epoch, `"token"`, `"password"`, `"command"`, `"path"`} {
		if strings.Contains(string(data), secret) {
			t.Fatal("internal authority leaked into offer")
		}
	}
	expired, e := s.AgentOffers(ctx, cert.Fingerprint(), now.Add(time.Minute))
	if e != nil || len(expired) != 0 {
		t.Fatal("expired dispatch offered", e)
	}
	if e = s.RevokeIdentity(ctx, "agent-1", now); e != nil {
		t.Fatal(e)
	}
	if _, e = s.AgentOffers(ctx, cert.Fingerprint(), now); e == nil {
		t.Fatal("revoked identity polled offers")
	}
}
