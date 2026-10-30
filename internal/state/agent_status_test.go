package state

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
	"ur-backupos/internal/agentwire"
)

func TestAgentObservationRequiresLiveIdentityAndProtectedExecution(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	seed(t, s)
	ctx := context.Background()
	now := time.Now().UTC()
	cert := testCredential(t, 50, now)
	token, e := s.InviteIdentity(ctx, agentPrincipal(), cert, now)
	if e != nil {
		t.Fatal(e)
	}
	claim, e := s.ClaimNext(ctx, now, 1, time.Minute)
	if e != nil {
		t.Fatal(e)
	}
	report := agentwire.Status{ProtocolVersion: 1, JobID: claim.ID, ExecutionID: claim.ExecutionID, Sequence: 1, Phase: "uploading"}
	data, _ := json.Marshal(report)
	if s.CheckAgentStatus(ctx, cert.Fingerprint(), data, now) == nil {
		t.Fatal("pending agent trusted")
	}
	if _, e = s.EnrollIdentity(ctx, token, cert, now); e != nil {
		t.Fatal(e)
	}
	if e = s.CheckAgentStatus(ctx, cert.Fingerprint(), data, now); e != nil {
		t.Fatal(e)
	}
	report.ExecutionID = strings.Repeat("b", 32)
	wrong, _ := json.Marshal(report)
	if s.CheckAgentStatus(ctx, cert.Fingerprint(), wrong, now) == nil {
		t.Fatal("foreign execution trusted")
	}
	if s.CheckAgentStatus(ctx, cert.Fingerprint(), data, now.Add(time.Minute)) == nil {
		t.Fatal("expired execution trusted")
	}
	inventory, e := s.Inventory(ctx)
	if e != nil || inventory[0].State != "running" || inventory[0].Reference != "" {
		t.Fatal("observation changed job outcome", e)
	}
	if e = s.RevokeIdentityAuthorized(ctx, "agent-1", agentPrincipal(), "", false, now); e == nil {
		t.Fatal("agent revoked without administrator")
	}
}

func TestAgentObservationRejectsLostProtectionAndRestart(t *testing.T) {
	for _, failure := range []string{"revoked", "locks", "restart", "scope"} {
		t.Run(failure, func(t *testing.T) {
			s, dir := testStore(t)
			defer s.Close()
			seed(t, s)
			ctx := context.Background()
			now := time.Now().UTC()
			cert := testCredential(t, 60, now)
			token, e := s.InviteIdentity(ctx, agentPrincipal(), cert, now)
			if e != nil {
				t.Fatal(e)
			}
			if _, e = s.EnrollIdentity(ctx, token, cert, now); e != nil {
				t.Fatal(e)
			}
			c, e := s.ClaimNext(ctx, now, 1, time.Minute)
			if e != nil {
				t.Fatal(e)
			}
			data, e := json.Marshal(agentwire.Status{ProtocolVersion: 1, JobID: c.ID, ExecutionID: c.ExecutionID, Sequence: 1, Phase: "uploading"})
			if e != nil {
				t.Fatal(e)
			}
			switch failure {
			case "revoked":
				e = s.RevokeIdentity(ctx, "agent-1", now)
			case "locks":
				_, e = s.db.Exec("DELETE FROM job_locks")
			case "scope":
				if e = s.CreateSource(ctx, Source{ID: "other", Kind: "linux"}); e == nil {
					_, e = s.db.Exec("UPDATE identity_sources SET source_id='other' WHERE identity_id='agent-1'")
				}
			case "restart":
				if e = s.Close(); e == nil {
					s, e = Open(ctx, dir)
					if e == nil {
						defer s.Close()
					}
				}
			}
			if e != nil {
				t.Fatal(e)
			}
			if s.CheckAgentStatus(ctx, cert.Fingerprint(), data, now) == nil {
				t.Fatal("lost protection accepted", failure)
			}
		})
	}
}
