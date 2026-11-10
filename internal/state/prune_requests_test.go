package state

import (
	"context"
	"strings"
	"testing"
	"time"
)

// The prune request is the durable admission for one queued prune job with
// the retention parameters its execution must apply. The request is a durable
// admission record, never a deletion permission.
func TestPruneRequestAdmissionReaderAndNegatives(t *testing.T) {
	s, _, _ := vaultFixture(t)
	defer s.Close()
	ctx := context.Background()
	owner := LocalVaultCaller()
	id := strings.Repeat("1", 32)
	window := 7 * 24 * time.Hour
	if err := s.CreatePruneRequest(ctx, owner, id, "daily", window, 3); err != nil {
		t.Fatal(err)
	}
	// An identical retry commits once and stays idempotent.
	if err := s.CreatePruneRequest(ctx, owner, id, "daily", window, 3); err != nil {
		t.Fatal(err)
	}
	r, err := s.PruneRequest(ctx, owner, id)
	if err != nil {
		t.Fatal(err)
	}
	if r.ID != id || r.PolicyID != "daily" || r.Window != window || r.KeepLast != 3 {
		t.Fatalf("request fields wrong: %+v", r)
	}
	inventory, err := s.Inventory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	pruneJobs := 0
	for _, c := range inventory {
		if c.ID == id {
			pruneJobs++
			if c.State != "queued" {
				t.Fatalf("prune job state wrong: %+v", c)
			}
		}
	}
	if pruneJobs != 1 {
		t.Fatalf("exactly one prune job expected: %d", pruneJobs)
	}
	// A changed meaning for the same ID is rejected.
	if err := s.CreatePruneRequest(ctx, owner, id, "daily", window, 4); err == nil {
		t.Fatal("changed keep-last accepted")
	}
	if err := s.CreatePruneRequest(ctx, owner, id, "daily", window+time.Hour, 3); err == nil {
		t.Fatal("changed window accepted")
	}
	// Unknown policies and unsafe parameters are rejected.
	if err := s.CreatePruneRequest(ctx, owner, strings.Repeat("2", 32), "unknown-policy", window, 3); err == nil {
		t.Fatal("unknown policy accepted")
	}
	if err := s.CreatePruneRequest(ctx, owner, strings.Repeat("2", 32), "daily", 30*time.Second, 3); err == nil {
		t.Fatal("below-window accepted")
	}
	if err := s.CreatePruneRequest(ctx, owner, strings.Repeat("2", 32), "daily", 11*365*24*time.Hour, 3); err == nil {
		t.Fatal("above-window accepted")
	}
	if err := s.CreatePruneRequest(ctx, owner, strings.Repeat("2", 32), "daily", window, -1); err == nil {
		t.Fatal("negative keep-last accepted")
	}
	// An existing job ID with a different meaning is rejected.
	if err := s.CreatePruneRequest(ctx, owner, "job-1", "daily", window, 3); err == nil {
		t.Fatal("existing backup job ID accepted")
	}
	// The recovery gate blocks the admission.
	if _, err := s.db.Exec("UPDATE vault_config SET recovery_pending=1"); err != nil {
		t.Fatal(err)
	}
	if err := s.CreatePruneRequest(ctx, owner, strings.Repeat("3", 32), "daily", window, 3); err == nil {
		t.Fatal("recovery pending accepted")
	}
	s.db.Exec("UPDATE vault_config SET recovery_pending=0")
	// Every committed admission call — including the idempotent retry —
	// carries one accepted retention.requested event naming the family.
	events, err := s.VaultAudit(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	requested := 0
	for _, e := range events {
		if e.Action == "retention.requested" && e.Accepted {
			requested++
		}
	}
	if requested != 2 {
		t.Fatalf("two accepted retention.requested events expected: %d", requested)
	}
}
