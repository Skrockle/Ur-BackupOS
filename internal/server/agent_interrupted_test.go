package server

import (
	"context"
	"testing"
	"time"

	"ur-backupos/internal/state"
)

// Red until docs/architecture/2026-12-27-agent-interrupted-backup.md is
// decided and implemented: a computer that started its backup and never
// answered again must not block its plan for ever. The interrupted run is
// never a success; the next attempt is a new execution.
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
	service.presence = planPresence // as for the plans of the appliance
	service.now = func() time.Time { return at.Add(planMaxRun + time.Hour) }
	if err := service.start(ctx); err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	time.Sleep(3 * service.poll)
	job := agentDispatchInventory(t, store)[0]
	if job.State != "queued" || job.ExecutionID != "" || job.Attempt != claim.Attempt {
		t.Fatalf("25 hours after the computer vanished: %s, execution %q", job.State, job.ExecutionID)
	}
}
