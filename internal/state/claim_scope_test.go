package state

import (
	"context"
	"testing"
	"time"
	"ur-backupos/internal/load"
)

func TestScopedClaimsLeaveUnsupportedWorkQueued(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	seed(t, s)
	ctx := context.Background()
	now := time.Now().UTC()
	if e := s.Enqueue(ctx, Job{ID: "first-restore", PolicyID: "daily", Kind: "restore"}); e != nil {
		t.Fatal(e)
	}
	scope := ClaimScope{PolicyIDs: []string{"daily"}, Kinds: []string{"backup"}}
	c, e := s.ClaimNextObservedScoped(ctx, now, 2, time.Minute, load.Sample{}, scope)
	if e != nil || c.Kind != "backup" {
		t.Fatal("unsupported operation claimed", e)
	}
	if e = s.Resolve(ctx, c, now.Add(time.Second), Outcome{JobID: c.ID, ExecutionID: c.ExecutionID, Status: Committed, Reference: "point", Quiescent: true}); e != nil {
		t.Fatal(e)
	}
	if _, e = s.ClaimNextObservedScoped(ctx, now.Add(2*time.Second), 2, time.Minute, load.Sample{}, scope); e != ErrNoJob {
		t.Fatal("executor touched unsupported queue", e)
	}
	inventory, e := s.Inventory(ctx)
	if e != nil {
		t.Fatal(e)
	}
	for _, job := range inventory {
		if job.ID == "first-restore" && (job.State != "queued" || job.Attempt != 0 || job.Token != "") {
			t.Fatal("unsupported work consumed an attempt")
		}
	}
	restore, e := s.ClaimNext(ctx, now.Add(3*time.Second), 2, time.Minute)
	if e != nil || restore.Kind != "restore" {
		t.Fatal("normal restore priority lost", e)
	}
}

func TestClaimScopeRejectsAmbiguousCapabilities(t *testing.T) {
	for _, scope := range []ClaimScope{
		{}, {PolicyIDs: []string{"daily"}}, {PolicyIDs: []string{"daily", "daily"}, Kinds: []string{"backup"}},
		{PolicyIDs: []string{"../daily"}, Kinds: []string{"backup"}},
		{PolicyIDs: []string{"daily"}, Kinds: []string{"backup", "backup"}},
		{PolicyIDs: []string{"daily"}, Kinds: []string{"shell"}},
	} {
		if scope.Validate() == nil {
			t.Fatal("invalid executor scope accepted")
		}
	}
	valid := ClaimScope{PolicyIDs: []string{"daily"}, Kinds: []string{"backup"}}
	if valid.Validate() != nil || valid.allows(Claim{Job: Job{PolicyID: "foreign", Kind: "backup"}}) || valid.allows(Claim{Job: Job{PolicyID: "daily", Kind: "restore"}}) {
		t.Fatal("executor scope widened")
	}
}
