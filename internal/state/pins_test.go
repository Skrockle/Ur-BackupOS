package state

import (
	"context"
	"strings"
	"testing"
	"time"
)

func pinSpec(id string) RetentionPin {
	return RetentionPin{ID: id, RepositoryID: "local-1", SnapshotID: strings.Repeat("a", 64), Reason: "Beweissicherung", CreatedBy: "auditor-1"}
}

func TestRetentionPinCreateListDelete(t *testing.T) {
	s, _, _ := vaultFixture(t)
	defer s.Close()
	ctx := context.Background()
	if err := s.CreateRetentionPin(ctx, LocalVaultCaller(), pinSpec(strings.Repeat("1", 32))); err != nil {
		t.Fatal(err)
	}
	pins, err := s.RetentionPins(ctx)
	if err != nil || len(pins) != 1 {
		t.Fatalf("pin inventory wrong: %v %v", pins, err)
	}
	if pins[0].SnapshotID != strings.Repeat("a", 64) || pins[0].RepositoryID != "local-1" || pins[0].Reason != "Beweissicherung" {
		t.Fatalf("pin fields wrong: %+v", pins[0])
	}
	if err := s.DeleteRetentionPin(ctx, LocalVaultCaller(), strings.Repeat("1", 32)); err != nil {
		t.Fatal(err)
	}
	pins, err = s.RetentionPins(ctx)
	if err != nil || len(pins) != 0 {
		t.Fatalf("deleted pin still listed: %v %v", pins, err)
	}
}

func TestRetentionPinRejectsUnsafeInput(t *testing.T) {
	s, _, _ := vaultFixture(t)
	defer s.Close()
	ctx := context.Background()
	if err := s.CreateRetentionPin(ctx, LocalVaultCaller(), pinSpec(strings.Repeat("2", 32))); err != nil {
		t.Fatal(err)
	}
	spec := pinSpec(strings.Repeat("3", 32))
	spec.RepositoryID = "unknown-repo"
	if err := s.CreateRetentionPin(ctx, LocalVaultCaller(), spec); err == nil {
		t.Fatal("unknown repository accepted")
	}
	spec = pinSpec(strings.Repeat("3", 32))
	spec.SnapshotID = "short"
	if err := s.CreateRetentionPin(ctx, LocalVaultCaller(), spec); err == nil {
		t.Fatal("invalid snapshot digest accepted")
	}
	spec = pinSpec(strings.Repeat("3", 32))
	spec.SnapshotID = strings.Repeat("a", 64)
	if err := s.CreateRetentionPin(ctx, LocalVaultCaller(), spec); err == nil {
		t.Fatal("duplicate snapshot pin accepted")
	}
	if err := s.DeleteRetentionPin(ctx, LocalVaultCaller(), strings.Repeat("9", 32)); err == nil {
		t.Fatal("unknown pin deletion accepted")
	}
}

func TestRetentionPinAuditedAtomically(t *testing.T) {
	s, _, _ := vaultFixture(t)
	defer s.Close()
	ctx := context.Background()
	if err := s.CreateRetentionPin(ctx, LocalVaultCaller(), pinSpec(strings.Repeat("4", 32))); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteRetentionPin(ctx, LocalVaultCaller(), strings.Repeat("4", 32)); err != nil {
		t.Fatal(err)
	}
	events, err := s.VaultAudit(ctx, LocalVaultCaller())
	if err != nil {
		t.Fatal(err)
	}
	var pinned, unpinned bool
	for _, e := range events {
		if e.Action == "retention.pinned" && e.Accepted {
			pinned = true
		}
		if e.Action == "retention.unpinned" && e.Accepted {
			unpinned = true
		}
	}
	if !pinned || !unpinned {
		t.Fatalf("pin lifecycle not audited: pinned=%v unpinned=%v", pinned, unpinned)
	}
}

func TestRetentionPinRecoveryGateBlocksMutation(t *testing.T) {
	s, _, _ := vaultFixture(t)
	defer s.Close()
	ctx := context.Background()
	if _, err := s.db.Exec("UPDATE vault_config SET recovery_pending=1"); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateRetentionPin(ctx, LocalVaultCaller(), pinSpec(strings.Repeat("5", 32))); err == nil {
		t.Fatal("recovery state admitted pin creation")
	}
	if err := s.DeleteRetentionPin(ctx, LocalVaultCaller(), strings.Repeat("5", 32)); err == nil {
		t.Fatal("recovery state admitted pin deletion")
	}
}

func TestRetentionPinClockAndReasonBounded(t *testing.T) {
	s, _, _ := vaultFixture(t)
	defer s.Close()
	ctx := context.Background()
	spec := pinSpec(strings.Repeat("6", 32))
	spec.Reason = strings.Repeat("r", 257)
	if err := s.CreateRetentionPin(ctx, LocalVaultCaller(), spec); err == nil {
		t.Fatal("oversized reason accepted")
	}
	spec = pinSpec(strings.Repeat("6", 32))
	spec.Reason = "ok"
	if err := s.CreateRetentionPin(ctx, LocalVaultCaller(), spec); err != nil {
		t.Fatal(err)
	}
	pins, err := s.RetentionPins(ctx)
	if err != nil || len(pins) != 1 {
		t.Fatal(err)
	}
	if pins[0].Created.IsZero() || pins[0].Created.After(time.Now().UTC()) {
		t.Fatalf("pin creation time wrong: %+v", pins[0])
	}
}
