package state

import (
	"context"
	"testing"
	"time"
)

// The computer reported the end of its backup, then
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

// An interrupted backup is queued again under a new execution, at most
// interruptedAttempts times, and ends visibly as failed.
func TestInterruptedAgentBackupTakesThreeAttempts(t *testing.T) {
	s, _, claim, _ := agentCompletionFixture(t)
	defer s.Close()
	ctx := context.Background()
	now := time.Now().UTC()
	executions := map[string]bool{}
	for attempt := 1; attempt <= interruptedAttempts; attempt++ {
		if claim.Attempt != attempt || executions[claim.ExecutionID] {
			t.Fatalf("attempt %d: %+v", attempt, claim)
		}
		executions[claim.ExecutionID] = true
		if err := s.ResolveAgentInterrupted(ctx, claim, now, false, false); err != nil {
			t.Fatal(err)
		}
		job := jobByID(t, s, claim.ID)
		want := "queued"
		if attempt == interruptedAttempts {
			want = "failed"
		}
		if job.State != want || want == "failed" && (job.FailureStage != "execute" || job.FailureClass != "canceled") {
			t.Fatalf("attempt %d: %+v", attempt, job)
		}
		if err := s.ResolveAgentInterrupted(ctx, claim, now, false, false); err == nil {
			t.Fatal("released execution was released twice")
		}
		now = now.Add(time.Minute)
		if want == "failed" {
			break
		}
		var err error
		if claim, err = s.ClaimNext(ctx, now, 1, time.Minute); err != nil {
			t.Fatal(err)
		}
	}
	// The next scheduled backup of the same plan runs normally.
	if err := s.Enqueue(ctx, Job{ID: "next", PolicyID: claim.PolicyID}); err != nil {
		t.Fatal(err)
	}
	if next, err := s.ClaimNext(ctx, now, 1, time.Minute); err != nil || next.ID != "next" || next.Attempt != 1 {
		t.Fatal("failed job blocks the next one", next, err)
	}
}

// Whether a reported end was checked decides, never the report alone.
func TestReportedEndIsReleasedOnlyAfterTheCheck(t *testing.T) {
	for _, c := range []struct {
		phase, code string
		checked, ok bool
	}{
		{"", "", false, true}, {"", "", true, false},
		{"scanning", "", false, true}, {"scanning", "", true, false},
		{"failed", "native_failure", false, true}, {"awaiting_reconciliation", "", false, true},
		{"ended", "", false, false}, {"ended", "", true, true},
	} {
		s, _, claim, fingerprint := agentCompletionFixture(t)
		now := time.Now().UTC()
		if c.phase != "" {
			recordAgentStatus(t, s, fingerprint, claim, c.phase, c.code, 1, now)
		}
		if err := s.ResolveAgentInterrupted(context.Background(), claim, now, c.checked, false); (err == nil) != c.ok {
			t.Errorf("%q checked=%v: %v", c.phase, c.checked, err)
		}
		if state := jobByID(t, s, claim.ID).State; (state == "queued") != c.ok || state == "succeeded" {
			t.Errorf("%q checked=%v: %s", c.phase, c.checked, state)
		}
		s.Close()
	}
}

// A reached storage limit ends the job at the first attempt, and the next
// backup of the plan starts normally.
func TestReachedLimitEndsTheJobAtOnce(t *testing.T) {
	s, _, claim, _ := agentCompletionFixture(t)
	defer s.Close()
	ctx := context.Background()
	now := time.Now().UTC()
	if err := s.ResolveAgentInterrupted(ctx, claim, now, false, true); err != nil {
		t.Fatal(err)
	}
	if job := jobByID(t, s, claim.ID); job.State != "failed" || job.FailureStage != "execute" || job.FailureClass != "quota" {
		t.Fatalf("%+v", job)
	}
	if err := s.Enqueue(ctx, Job{ID: "next", PolicyID: claim.PolicyID}); err != nil {
		t.Fatal(err)
	}
	if next, err := s.ClaimNext(ctx, now, 1, time.Minute); err != nil || next.ID != "next" {
		t.Fatal("reached limit blocks the next backup", next, err)
	}
}
