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

// A restore-only policy stays claimable for restore capability only. Every
// other kind — backup, archive, prune, catalog and unknown kinds — is refused
// for that policy, while an ordinary policy in the same scope keeps its kinds.
func TestRestoreOnlyScopeRefusesEveryNonRestoreKind(t *testing.T) {
	scope := ClaimScope{PolicyIDs: []string{"agent-daily", "local-daily"}, Kinds: []string{"backup", "restore", "archive", "prune"}, RestoreOnly: []string{"agent-daily"}, Restores: []RestoreClaimCapability{
		{PolicyID: "agent-daily", DestinationID: "restore-volume", DestinationDigest: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Selection: RestoreWholeRoot},
		{PolicyID: "local-daily", DestinationID: "restore-volume", DestinationDigest: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", Selection: RestoreWholeRoot},
	}}
	if err := scope.Validate(); err != nil {
		t.Fatal("restore-only scope rejected:", err)
	}
	for _, kind := range []string{"backup", "archive", "prune", "unknown"} {
		if scope.allows(Claim{PolicyID: "agent-daily", Kind: kind}) {
			t.Fatalf("restore-only policy allowed kind %s", kind)
		}
		if scope.allows(Claim{PolicyID: "local-daily", Kind: kind}) != (kind != "unknown") {
			t.Fatalf("ordinary policy kind %s differs from the declared scope", kind)
		}
	}
	if !scope.allows(Claim{PolicyID: "agent-daily", Kind: "restore"}) {
		t.Fatal("restore-only policy lost its restore capability")
	}
	// Fail-closed validation: unknown policy, duplicate entry and a catalog
	// capability on a restore-only policy are rejected.
	invalid := []ClaimScope{
		{PolicyIDs: []string{"agent-daily"}, Kinds: []string{"restore"}, RestoreOnly: []string{"other"}},
		{PolicyIDs: []string{"agent-daily"}, Kinds: []string{"restore"}, RestoreOnly: []string{"agent-daily", "agent-daily"}},
		{PolicyIDs: []string{"agent-daily"}, Kinds: []string{"restore", CatalogJob}, RestoreOnly: []string{"agent-daily"}, Restores: []RestoreClaimCapability{{PolicyID: "agent-daily", DestinationID: "restore-volume", DestinationDigest: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Selection: RestoreWholeRoot}}, Catalogs: []CatalogClaimCapability{{PolicyID: "agent-daily", DestinationID: "restore-volume", DestinationDigest: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}}},
	}
	for _, candidate := range invalid {
		if err := candidate.Validate(); err == nil {
			t.Fatal("invalid restore-only scope accepted")
		}
	}
}
