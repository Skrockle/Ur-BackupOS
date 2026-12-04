package state

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
	"ur-backupos/internal/agentwire"
)

func agentCompletionFixture(t *testing.T) (*Store, string, Claim, string) {
	s, dir := testStore(t)
	seed(t, s)
	ctx := context.Background()
	now := time.Now().UTC()
	cert := testCredential(t, 400, now)
	token, e := s.InviteIdentity(ctx, agentPrincipal(), cert, now)
	if e != nil {
		t.Fatal(e)
	}
	claim, e := s.ClaimNext(ctx, now, 1, time.Minute)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.EnrollIdentity(ctx, token, cert, now); e != nil {
		t.Fatal(e)
	}
	if e = s.BindAgentDispatch(ctx, claim, "agent-1", now); e != nil {
		t.Fatal(e)
	}
	return s, dir, claim, cert.Fingerprint()
}

func recordAgentStatus(t *testing.T, s *Store, fingerprint string, claim Claim, phase, errorCode string, sequence uint64, now time.Time) {
	t.Helper()
	report := agentwire.Status{ProtocolVersion: agentwire.Version, JobID: claim.ID, ExecutionID: claim.ExecutionID, Sequence: sequence, Phase: phase, ErrorCode: errorCode}
	data, e := json.Marshal(report)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.RecordAgentStatus(context.Background(), fingerprint, data, now); e != nil {
		t.Fatal(e)
	}
}

func TestAgentCompletionCandidatesReturnHeldDispatches(t *testing.T) {
	s, dir, claim, fingerprint := agentCompletionFixture(t)
	defer s.Close()
	ctx := context.Background()
	now := time.Now().UTC()
	recordAgentStatus(t, s, fingerprint, claim, "ended", "", 1, now)
	before, e := s.InspectClaim(ctx, claim, now)
	if e != nil {
		t.Fatal(e)
	}
	candidates, e := s.AgentCompletionCandidates(ctx, now)
	if e != nil {
		t.Fatal("held dispatch not enumerated", e)
	}
	if len(candidates) != 1 {
		t.Fatalf("expected one candidate, got %d", len(candidates))
	}
	candidate := candidates[0]
	if candidate.Identity != "agent-1" || candidate.Claim.ID != claim.ID || candidate.Claim.ExecutionID != claim.ExecutionID || candidate.Claim.Token != claim.Token || candidate.Claim.Epoch != claim.Epoch {
		t.Fatal("candidate lost the held claim binding", candidate)
	}
	if candidate.Claim.Kind != "backup" || candidate.Claim.State != "running" {
		t.Fatal("candidate lost the execution kind/state", candidate)
	}
	after, e := s.InspectClaim(ctx, claim, now)
	if e != nil {
		t.Fatal(e)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatal("read-only enumeration changed the claim")
	}
	var locks int
	if e = s.db.QueryRow("SELECT count(*) FROM job_locks").Scan(&locks); e != nil || locks == 0 {
		t.Fatal("read-only enumeration touched resource locks", e)
	}
	// A restarted controller fences previous epochs; historical dispatches are
	// never adopted after restart.
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	reopened, e := Open(ctx, dir)
	if e != nil {
		t.Fatal(e)
	}
	defer reopened.Close()
	candidates, e = reopened.AgentCompletionCandidates(ctx, now)
	if e != nil || len(candidates) != 0 {
		t.Fatal("restart adopted a fenced previous epoch dispatch", e, candidates)
	}
}

func TestAgentCompletionCandidatesRejectUnboundAndLostClaims(t *testing.T) {
	s, _, claim, fingerprint := agentCompletionFixture(t)
	defer s.Close()
	ctx := context.Background()
	now := time.Now().UTC()
	recordAgentStatus(t, s, fingerprint, claim, "ended", "", 1, now)
	if e := s.Enqueue(ctx, Job{ID: "job-3", PolicyID: "daily"}); e != nil {
		t.Fatal(e)
	}
	// A second queued job on the same policy shares its resource locks and
	// stays queued; it must never be enumerated.
	if _, e := s.ClaimNext(ctx, now, 2, time.Minute); !errors.Is(e, ErrNoJob) {
		t.Fatal("second job on a held policy was claimed", e)
	}
	candidates, e := s.AgentCompletionCandidates(ctx, now)
	if e != nil || len(candidates) != 1 || candidates[0].Claim.ID != claim.ID {
		t.Fatal("unbound execution enumerated", e, candidates)
	}
	if _, e = s.db.Exec("UPDATE job_runs SET claim_token='',lease_until=0 WHERE job_id=?", claim.ID); e != nil {
		t.Fatal(e)
	}
	candidates, e = s.AgentCompletionCandidates(ctx, now)
	if e != nil || len(candidates) != 0 {
		t.Fatal("lost claim enumerated", e, candidates)
	}
	if _, e = s.db.Exec("UPDATE job_runs SET claim_token=?,lease_until=? WHERE job_id=?", claim.Token, now.Add(-time.Second).UnixNano(), claim.ID); e != nil {
		t.Fatal(e)
	}
	candidates, e = s.AgentCompletionCandidates(ctx, now)
	if e != nil || len(candidates) != 0 {
		t.Fatal("expired lease enumerated", e, candidates)
	}
	if _, e = s.db.Exec("UPDATE agent_dispatches SET owner_epoch=?", strings.Repeat("e", 32)); e != nil {
		t.Fatal(e)
	}
	if _, e = s.db.Exec("UPDATE job_runs SET lease_until=? WHERE job_id=?", now.Add(time.Minute).UnixNano(), claim.ID); e != nil {
		t.Fatal(e)
	}
	candidates, e = s.AgentCompletionCandidates(ctx, now)
	if e != nil || len(candidates) != 0 {
		t.Fatal("foreign epoch dispatch enumerated", e, candidates)
	}
}

func TestAgentCompletionCandidatesRejectFailedObservations(t *testing.T) {
	s, _, first, fingerprint := agentCompletionFixture(t)
	defer s.Close()
	now := time.Now().UTC()
	recordAgentStatus(t, s, fingerprint, first, "failed", "native_failure", 1, now)
	candidates, e := s.AgentCompletionCandidates(context.Background(), now)
	if e != nil || len(candidates) != 0 {
		t.Fatal("failed observation did not block completion", e, candidates)
	}
}

func TestAgentCompletionCandidatesRejectAwaitingObservations(t *testing.T) {
	s, _, first, fingerprint := agentCompletionFixture(t)
	defer s.Close()
	now := time.Now().UTC()
	recordAgentStatus(t, s, fingerprint, first, "awaiting_reconciliation", "", 1, now)
	candidates, e := s.AgentCompletionCandidates(context.Background(), now)
	if e != nil || len(candidates) != 0 {
		t.Fatal("awaiting observation did not block completion", e, candidates)
	}
}

func TestAgentCompletionCandidatesFailClosedOnCorruptEvidence(t *testing.T) {
	s, _, claim, fingerprint := agentCompletionFixture(t)
	defer s.Close()
	ctx := context.Background()
	now := time.Now().UTC()
	recordAgentStatus(t, s, fingerprint, claim, "uploading", "", 1, now)
	if _, e := s.AgentCompletionCandidates(ctx, now); e != nil {
		t.Fatal(e)
	}
	if _, e := s.db.Exec("UPDATE agent_dispatches SET observation_hash=?", strings.Repeat("0", 64)); e != nil {
		t.Fatal(e)
	}
	if _, e := s.AgentCompletionCandidates(ctx, now); e == nil {
		t.Fatal("corrupt observation hash accepted")
	}
	if _, e := s.db.Exec("UPDATE agent_dispatches SET observation_json='{}'"); e != nil {
		t.Fatal(e)
	}
	if _, e := s.AgentCompletionCandidates(ctx, now); e == nil {
		t.Fatal("corrupt observation payload accepted")
	}
}

func TestAgentCompletionResolveRejectsNewerNegativeObservation(t *testing.T) {
	s, _, claim, fingerprint := agentCompletionFixture(t)
	defer s.Close()
	ctx, now := context.Background(), time.Now().UTC()
	recordAgentStatus(t, s, fingerprint, claim, "ended", "", 1, now)
	candidates, e := s.AgentCompletionCandidates(ctx, now)
	if e != nil || len(candidates) != 1 {
		t.Fatal("held dispatch not enumerated", e, candidates)
	}
	// The failure report lands after enumeration and before the completion
	// owner resolves: the stale candidate must never commit success.
	recordAgentStatus(t, s, fingerprint, claim, "failed", "native_failure", 2, now)
	outcome := Outcome{JobID: claim.ID, ExecutionID: claim.ExecutionID, Status: Committed, Reference: strings.Repeat("d", 64), Quiescent: true}
	if e = s.ResolveAgentCompletion(ctx, claim, now, outcome, evidenceFor(outcome.Reference)); e == nil {
		t.Fatal("newer negative observation did not block the agent commit")
	}
	inventory, e := s.Inventory(ctx)
	if e != nil || len(inventory) != 1 || inventory[0].State != "running" || inventory[0].Reference != "" {
		t.Fatal("blocked commit changed job state or minted a reference", e, inventory)
	}
	if e = s.ResolveAgentCompletion(ctx, claim, now, Outcome{JobID: claim.ID, ExecutionID: claim.ExecutionID, Status: Unknown}, evidenceFor(Outcome{JobID: claim.ID, ExecutionID: claim.ExecutionID, Status: Unknown}.Reference)); e == nil {
		t.Fatal("negative observation did not block even an unknown outcome")
	}
}

func TestAgentCompletionResolveRequiresEndedTerminalObservation(t *testing.T) {
	s, _, claim, fingerprint := agentCompletionFixture(t)
	defer s.Close()
	ctx, now := context.Background(), time.Now().UTC()
	// A progress-only observation proves no process end: silence must fence.
	recordAgentStatus(t, s, fingerprint, claim, "uploading", "", 1, now)
	reference := strings.Repeat("d", 64)
	if e := s.ResolveAgentCompletion(ctx, claim, now, Outcome{JobID: claim.ID, ExecutionID: claim.ExecutionID, Status: Committed, Reference: reference, Quiescent: true}, evidenceFor(Outcome{JobID: claim.ID, ExecutionID: claim.ExecutionID, Status: Committed, Reference: reference, Quiescent: true}.Reference)); e == nil {
		t.Fatal("progress observation without terminal end committed")
	}
	inventory, e := s.Inventory(ctx)
	if e != nil || len(inventory) != 1 || inventory[0].State != "running" || inventory[0].Reference != "" {
		t.Fatal("fenced resolve changed job state or minted a reference", e, inventory)
	}
	// The terminal process-end observation is the only admitting last word.
	recordAgentStatus(t, s, fingerprint, claim, "ended", "", 2, now)
	if e := s.ResolveAgentCompletion(ctx, claim, now, Outcome{JobID: claim.ID, ExecutionID: claim.ExecutionID, Status: Committed, Reference: reference, Quiescent: true}, evidenceFor(Outcome{JobID: claim.ID, ExecutionID: claim.ExecutionID, Status: Committed, Reference: reference, Quiescent: true}.Reference)); e != nil {
		t.Fatal("terminal ended observation blocked a verified commit", e)
	}
	inventory, e = s.Inventory(ctx)
	if e != nil || len(inventory) != 1 || inventory[0].State != "succeeded" || inventory[0].Reference != reference {
		t.Fatal("verified commit was not recorded", e, inventory)
	}
}

func TestAgentCompletionResolveFencesWithoutAnyObservation(t *testing.T) {
	s, _, claim, _ := agentCompletionFixture(t)
	defer s.Close()
	ctx, now := context.Background(), time.Now().UTC()
	candidates, e := s.AgentCompletionCandidates(ctx, now)
	if e != nil || len(candidates) != 0 {
		t.Fatal("silent dispatch enumerated as completable", e, candidates)
	}
	if e := s.ResolveAgentCompletion(ctx, claim, now, Outcome{JobID: claim.ID, ExecutionID: claim.ExecutionID, Status: Committed, Reference: strings.Repeat("d", 64), Quiescent: true}, evidenceFor(Outcome{JobID: claim.ID, ExecutionID: claim.ExecutionID, Status: Committed, Reference: strings.Repeat("d", 64), Quiescent: true}.Reference)); e == nil {
		t.Fatal("silent agent failure committed")
	}
	inventory, e := s.Inventory(ctx)
	if e != nil || len(inventory) != 1 || inventory[0].State != "running" || inventory[0].Reference != "" {
		t.Fatal("fenced resolve changed job state or minted a reference", e, inventory)
	}
}

func TestAgentCompletionCandidatesRejectProgressObservations(t *testing.T) {
	s, _, first, fingerprint := agentCompletionFixture(t)
	defer s.Close()
	now := time.Now().UTC()
	recordAgentStatus(t, s, fingerprint, first, "scanning", "", 1, now)
	candidates, e := s.AgentCompletionCandidates(context.Background(), now)
	if e != nil || len(candidates) != 0 {
		t.Fatal("progress observation enumerated as completable", e, candidates)
	}
}

func TestAgentCompletionResolveRejectsLateFailedAfterEnded(t *testing.T) {
	s, _, claim, fingerprint := agentCompletionFixture(t)
	defer s.Close()
	ctx, now := context.Background(), time.Now().UTC()
	recordAgentStatus(t, s, fingerprint, claim, "ended", "", 1, now)
	candidates, e := s.AgentCompletionCandidates(ctx, now)
	if e != nil || len(candidates) != 1 {
		t.Fatal("ended execution not enumerated", e, candidates)
	}
	recordAgentStatus(t, s, fingerprint, claim, "failed", "native_failure", 2, now)
	if e := s.ResolveAgentCompletion(ctx, claim, now, Outcome{JobID: claim.ID, ExecutionID: claim.ExecutionID, Status: Committed, Reference: strings.Repeat("d", 64), Quiescent: true}, evidenceFor(Outcome{JobID: claim.ID, ExecutionID: claim.ExecutionID, Status: Committed, Reference: strings.Repeat("d", 64), Quiescent: true}.Reference)); e == nil {
		t.Fatal("late failed correction after ended committed")
	}
}

func TestAgentCompletionResolveFailsClosedOnUnboundDispatch(t *testing.T) {
	s, _, claim, _ := agentCompletionFixture(t)
	defer s.Close()
	ctx, now := context.Background(), time.Now().UTC()
	outcome := Outcome{JobID: claim.ID, ExecutionID: claim.ExecutionID, Status: Committed, Reference: strings.Repeat("d", 64), Quiescent: true}
	// A dispatch bound to another owner epoch is never adopted.
	if _, e := s.db.Exec("UPDATE agent_dispatches SET owner_epoch=?", strings.Repeat("e", 32)); e != nil {
		t.Fatal(e)
	}
	if e := s.ResolveAgentCompletion(ctx, claim, now, outcome, evidenceFor(outcome.Reference)); e == nil {
		t.Fatal("foreign epoch dispatch admitted an agent commit")
	}
	if _, e := s.db.Exec("UPDATE agent_dispatches SET owner_epoch=?", s.epoch); e != nil {
		t.Fatal(e)
	}
	// Corrupt observation evidence blocks instead of silently committing.
	if _, e := s.db.Exec("UPDATE agent_dispatches SET last_sequence=1,observation_hash=?,observation_json='{}'", strings.Repeat("0", 64)); e != nil {
		t.Fatal(e)
	}
	if e := s.ResolveAgentCompletion(ctx, claim, now, outcome, evidenceFor(outcome.Reference)); e == nil {
		t.Fatal("corrupt dispatch evidence admitted an agent commit")
	}
}

func TestAgentCompletionCandidatesIgnoreUnownedReconcilingClaims(t *testing.T) {
	s, _, claim, fingerprint := agentCompletionFixture(t)
	defer s.Close()
	ctx := context.Background()
	now := time.Now().UTC()
	recordAgentStatus(t, s, fingerprint, claim, "ended", "", 1, now)
	candidates, e := s.AgentCompletionCandidates(ctx, now)
	if e != nil || len(candidates) != 1 {
		t.Fatal(e, candidates)
	}
	// Without verified evidence the service resolves nothing: the claim keeps
	// its lease and locks and merely moves to unowned reconciliation.
	if e = s.Resolve(ctx, claim, now, Outcome{JobID: claim.ID, ExecutionID: claim.ExecutionID, Status: Unknown}); e != nil {
		t.Fatal(e)
	}
	candidates, e = s.AgentCompletionCandidates(ctx, now)
	if e != nil || len(candidates) != 0 {
		t.Fatal("unowned reconciling claim enumerated", e, candidates)
	}
}

// evidenceFor builds well-formed manifest evidence for one data reference.
func evidenceFor(reference string) AgentManifestEvidence {
	return AgentManifestEvidence{ManifestSnapshotID: strings.Repeat("c", 64), ManifestDigest: strings.Repeat("b", 64), DataSnapshotID: reference, DataDigest: strings.Repeat("e", 64), Entries: 3}
}

func TestAgentCompletionResolveRequiresManifestEvidence(t *testing.T) {
	s, _, claim, fingerprint := agentCompletionFixture(t)
	defer s.Close()
	ctx, now := context.Background(), time.Now().UTC()
	recordAgentStatus(t, s, fingerprint, claim, "ended", "", 1, now)
	reference := strings.Repeat("d", 64)
	outcome := Outcome{JobID: claim.ID, ExecutionID: claim.ExecutionID, Status: Committed, Reference: reference, Quiescent: true}
	good := evidenceFor(reference)
	bad := map[string]func(*AgentManifestEvidence){
		"none":                 func(e *AgentManifestEvidence) { *e = AgentManifestEvidence{} },
		"other-data-reference": func(e *AgentManifestEvidence) { e.DataSnapshotID = strings.Repeat("a", 64) },
		"manifest-is-data":     func(e *AgentManifestEvidence) { e.ManifestSnapshotID = reference },
		"malformed-manifest":   func(e *AgentManifestEvidence) { e.ManifestSnapshotID = "nothex" },
		"missing-digest":       func(e *AgentManifestEvidence) { e.ManifestDigest = "" },
		"too-many-entries":     func(e *AgentManifestEvidence) { e.Entries = 1<<20 + 1 },
	}
	for name, edit := range bad {
		evidence := good
		edit(&evidence)
		if e := s.ResolveAgentCompletion(ctx, claim, now, outcome, evidence); e == nil {
			t.Fatal(name, "committed without valid manifest evidence")
		}
	}
	inventory, e := s.Inventory(ctx)
	if e != nil || len(inventory) != 1 || inventory[0].State != "running" || inventory[0].Reference != "" {
		t.Fatal("rejected evidence changed job state or minted a reference", e, inventory)
	}
	if e := s.ResolveAgentCompletion(ctx, claim, now, outcome, good); e != nil {
		t.Fatal("valid manifest evidence blocked the commit", e)
	}
}
