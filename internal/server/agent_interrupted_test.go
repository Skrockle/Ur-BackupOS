package server

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"ur-backupos/internal/agentwire"
	"ur-backupos/internal/restgateway"
	native "ur-backupos/internal/restic"
	"ur-backupos/internal/state"
)

func waitForState(t *testing.T, store *state.Store, want string) state.Claim {
	t.Helper()
	var job state.Claim
	for until := time.Now().Add(10 * time.Second); time.Now().Before(until); time.Sleep(20 * time.Millisecond) {
		for _, c := range agentDispatchInventory(t, store) {
			if c.ID == "job" {
				job = c
			}
		}
		if job.State == want {
			return job
		}
	}
	t.Fatalf("job is %s, want %s", job.State, want)
	return job
}

// A computer that started its backup and never answered again must not block
// its plan for ever. The interrupted run is never a success; the next attempt
// is a new execution and waits until the computer is back.
func TestInterruptedAgentBackupIsReleasedForANewAttempt(t *testing.T) {
	store := agentDispatchEvidenceStore(t)
	fingerprint := agentDispatchEnroll(t, store)
	ctx := context.Background()
	at := time.Now().UTC()
	if err := store.Enqueue(ctx, state.Job{ID: "job", PolicyID: "daily"}); err != nil {
		t.Fatal(err)
	}
	claim := agentDispatchExpired(t, store, fingerprint, at, "scanning")
	registry, _ := agentDispatchRegistry(t, agentDispatchDailyRegistration("agent"))
	service := agentDispatchTestService(t, store, registry, 0)
	service.presence, service.interrupts = planPresence, true // as for the plans of the appliance
	service.now = func() time.Time { return time.Now().UTC().Add(time.Hour) }
	if err := service.start(ctx); err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	time.Sleep(3 * service.poll)
	job := agentDispatchInventory(t, store)[0]
	if job.State != "queued" || job.ExecutionID != "" || job.Attempt != claim.Attempt {
		t.Fatalf("an hour after the computer vanished: %s, execution %q", job.State, job.ExecutionID)
	}
	service.present("agent")
	if job = waitForState(t, store, "running"); job.ExecutionID == claim.ExecutionID || job.Attempt != claim.Attempt+1 {
		t.Fatalf("returned computer did not get a new attempt: %+v", job)
	}
}

// interruptFixture is a computer that received its key and uses its repository.
func interruptFixture(t *testing.T) (agentGrantFixture, restgateway.Binding) {
	t.Helper()
	f := newAgentGrantFixture(t, true, func(s *agentDispatchService) {
		s.presence, s.interrupts = planPresence, true // as for the plans of the appliance
		s.present("agent")
	})
	b := restgateway.Binding{SourceID: "source", RepositoryID: "repo"}
	if _, ok := f.service.admit("agent", b, f.offer.ExecutionID); ok {
		t.Fatal("repository open before the key was released")
	}
	if _, err := f.service.grant(context.Background(), f.fingerprint, f.request()); err != nil {
		t.Fatal(err)
	}
	return f, b
}

func TestRepositoryIsOpenOnlyForTheCurrentExecution(t *testing.T) {
	f, b := interruptFixture(t)
	old := f.offer.ExecutionID
	for name, c := range map[string]struct {
		agent, execution string
		b                restgateway.Binding
	}{
		"other computer":   {"other", old, b},
		"other repository": {"agent", old, restgateway.Binding{SourceID: "source", RepositoryID: "local-repo"}},
		"other execution":  {"agent", "0123456789abcdef0123456789abcdef", b},
		"no execution":     {"agent", "", b},
	} {
		if _, ok := f.service.admit(c.agent, c.b, c.execution); ok {
			t.Error("admitted:", name)
		}
	}
	done, ok := f.service.admit("agent", b, old)
	if !ok {
		t.Fatal("current execution refused")
	}
	// The computer was switched off and on again and asks for its key once more
	// while one old request is still running.
	f.service.asksAgain("other", f.request())
	if second, ok := f.service.admit("agent", b, old); !ok {
		t.Fatal("another computer ended the run")
	} else {
		second()
	}
	f.service.asksAgain("agent", f.request())
	if _, ok := f.service.admit("agent", b, old); ok {
		t.Fatal("ended execution still reaches the repository")
	}
	waitForState(t, f.store, "reconciling")
	time.Sleep(f.service.lease + time.Second)
	if job := waitForState(t, f.store, "reconciling"); job.ExecutionID != old {
		t.Fatal("released while a request was running", job)
	}
	done()
	f.service.present("agent")
	job := waitForState(t, f.store, "running")
	if job.ExecutionID == old || job.Attempt != 2 {
		t.Fatalf("no new attempt: %+v", job)
	}
	// The inventory may show the claim before it is bound to the computer.
	request := agentwire.GrantRequest{ProtocolVersion: agentwire.GrantVersion, JobID: "job", ExecutionID: job.ExecutionID}
	err := errAgentGrant
	for i := 0; err != nil && i < 100; i++ {
		if _, err = f.service.grant(context.Background(), f.fingerprint, request); err != nil {
			time.Sleep(5 * time.Millisecond)
		}
	}
	if err != nil {
		t.Fatal("new attempt got no key", err)
	}
	// The old run wakes up late, next to the new one.
	if _, ok := f.service.admit("agent", b, old); ok {
		t.Fatal("old execution writes next to the new one")
	}
	if done, ok := f.service.admit("agent", b, job.ExecutionID); !ok {
		t.Fatal("new execution refused")
	} else {
		done()
	}
}

// The check of a reported end starts with the closed access: only then do left
// over locks not matter.
func TestReportedEndClosesTheAccessBeforeTheCheck(t *testing.T) {
	f, b := interruptFixture(t)
	execution := f.offer.ExecutionID
	done, ok := f.service.admit("agent", b, execution)
	if !ok {
		t.Fatal("current execution refused")
	}
	if f.service.closeAccess(execution) {
		t.Fatal("closed while a request was running")
	}
	if _, ok := f.service.admit("agent", b, execution); ok {
		t.Fatal("ended execution still reaches the repository")
	}
	done()
	if !f.service.closeAccess(execution) || !f.service.closeAccess("0123456789abcdef0123456789abcdef") {
		t.Fatal("access without requests is not closed")
	}
	time.Sleep(3 * f.service.poll)
	if job := waitForState(t, f.store, "running"); job.ExecutionID != execution {
		t.Fatal("closing the access ended the run", job)
	}

	for name, closeAccess := range map[string]func(string) bool{"no gate": nil, "open": func(string) bool { return false }, "closed": func(string) bool { return true }} {
		store, claim, fingerprint := agentCompletionFixture(t)
		recordTerminalEnded(t, store, fingerprint, claim, 1)
		verifier := &fakeCompletionVerifier{err: native.ErrUncertain}
		service := &agentCompletionService{verifier: verifier, store: store, operation: 2 * time.Second, lease: time.Second, closeAccess: closeAccess}
		service.complete(context.Background(), state.AgentCompletionCandidate{Claim: claim, Identity: "agent"})
		if verifier.closed != (name == "closed") {
			t.Errorf("%s: check was told closed=%v", name, verifier.closed)
		}
	}
}

func TestReportedFailureAndSilenceEndTheRun(t *testing.T) {
	for _, silent := range []bool{false, true} {
		f, b := interruptFixture(t)
		if silent {
			f.service.mu.Lock()
			f.service.seen["agent"] = time.Now().Add(-planPresence)
			f.service.mu.Unlock()
		} else {
			data, _ := json.Marshal(agentwire.Status{ProtocolVersion: agentwire.Version, JobID: "job", ExecutionID: f.offer.ExecutionID, Sequence: 1, Phase: "failed", ErrorCode: "native_failure"})
			if err := f.store.RecordAgentStatus(context.Background(), f.fingerprint, data, time.Now().UTC()); err != nil {
				t.Fatal(err)
			}
		}
		var job state.Claim
		for until := time.Now().Add(10 * time.Second); time.Now().Before(until) && (job.ID == "" || job.ExecutionID == f.offer.ExecutionID); time.Sleep(20 * time.Millisecond) {
			job = agentDispatchInventory(t, f.store)[0]
		}
		if job.ExecutionID == f.offer.ExecutionID || silent && job.State != "queued" {
			t.Fatalf("silent=%v: %+v", silent, job)
		}
		if _, ok := f.service.admit("agent", b, f.offer.ExecutionID); ok {
			t.Fatal("ended execution still reaches the repository")
		}
	}
}

// The computer may be switched off after it reported the end.
func TestSilenceAfterTheReportedEndKeepsTheClaimForTheCheck(t *testing.T) {
	f, _ := interruptFixture(t)
	recordTerminalEnded(t, f.store, f.fingerprint, agentDispatchInventory(t, f.store)[0], 1)
	f.service.mu.Lock()
	f.service.seen["agent"] = time.Now().Add(-planPresence)
	f.service.mu.Unlock()
	time.Sleep(f.service.lease + time.Second)
	if job := agentDispatchInventory(t, f.store)[0]; job.State != "running" || job.ExecutionID != f.offer.ExecutionID {
		t.Fatalf("%+v", job)
	}
}

// A backup that was read completely and is not the whole one is repeated, but
// only after its execution is shut out. Without a gate it stays.
func TestIncompleteBackupIsRepeatedOnlyWhenShutOut(t *testing.T) {
	for name, c := range map[string]struct {
		shutOut func(string) bool
		want    string
	}{
		"no gate":         {nil, "running"},
		"request running": {func(string) bool { return false }, "running"},
		"shut out":        {func(string) bool { return true }, "queued"},
	} {
		store, claim, fingerprint := agentCompletionFixture(t)
		recordTerminalEnded(t, store, fingerprint, claim, 1)
		service := &agentCompletionService{verifier: &fakeCompletionVerifier{err: native.ErrNotCompleted}, store: store, operation: 2 * time.Second, lease: time.Second, shutOut: c.shutOut}
		service.complete(context.Background(), state.AgentCompletionCandidate{Claim: claim, Identity: "agent"})
		if job := agentCompletionJobState(t, store, claim.ID); job.State != c.want {
			t.Errorf("%s: %s, want %s", name, job.State, c.want)
		}
	}
}

// A reached limit ends the backup at its first attempt with its own cause. It
// only counts for the backup that is running for that plan with its key.
func TestReachedLimitEndsTheRunWithoutRetry(t *testing.T) {
	for _, policy := range []string{"daily", "other"} {
		f, _ := interruptFixture(t)
		f.service.limitReached(policy)
		data, _ := json.Marshal(agentwire.Status{ProtocolVersion: agentwire.Version, JobID: "job", ExecutionID: f.offer.ExecutionID, Sequence: 1, Phase: "failed", ErrorCode: "native_failure"})
		if err := f.store.RecordAgentStatus(context.Background(), f.fingerprint, data, time.Now().UTC()); err != nil {
			t.Fatal(err)
		}
		if policy == "other" {
			if job := waitForState(t, f.store, "running"); job.ExecutionID == f.offer.ExecutionID {
				for until := time.Now().Add(10 * time.Second); time.Now().Before(until) && job.ExecutionID == f.offer.ExecutionID; time.Sleep(20 * time.Millisecond) {
					job = agentDispatchInventory(t, f.store)[0]
				}
				if job.ExecutionID == f.offer.ExecutionID || job.State == "failed" {
					t.Fatalf("limit of another plan ended the job: %+v", job)
				}
			}
			continue
		}
		if job := waitForState(t, f.store, "failed"); job.Attempt != 1 {
			t.Fatalf("%+v", job)
		}
		snapshot, err := f.store.Snapshot(context.Background())
		if err != nil || snapshot.Jobs[0].FailureStage != "execute" || snapshot.Jobs[0].FailureClass != "quota" {
			t.Fatal(snapshot.Jobs, err)
		}
		if f.service.isFull(f.offer.ExecutionID) {
			t.Fatal("finished execution is still remembered")
		}
	}
}
