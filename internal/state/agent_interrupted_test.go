package state

import (
	"context"
	"testing"
	"time"
)

// Red until docs/architecture/2026-12-27-agent-interrupted-backup.md is
// decided and implemented: the computer reported the end of its backup, then
// the server restarted before it had checked the snapshot. The new server run
// must be able to check it with the same evidence as without a restart.
func TestEndedAgentBackupIsCheckedAfterAServerRestart(t *testing.T) {
	s, dir, claim, fingerprint := agentCompletionFixture(t)
	ctx := context.Background()
	now := time.Now().UTC()
	recordAgentStatus(t, s, fingerprint, claim, "ended", "", 1, now)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now = now.Add(2 * time.Minute)
	held, err := s.ClaimNext(ctx, now, 1, time.Minute)
	if err != nil || !held.Reconciling || held.ExecutionID != claim.ExecutionID {
		t.Fatal("restart did not hand out the interrupted execution", held, err)
	}
	candidates, err := s.AgentCompletionCandidates(ctx, now)
	if err != nil || len(candidates) != 1 || candidates[0].Claim.ExecutionID != claim.ExecutionID {
		t.Fatalf("ended backup is not checked after the restart: %d candidates, %v", len(candidates), err)
	}
}
