package state

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"ur-backupos/internal/witness"
)

// Bounded ledgers surface honest usage counts and an alarm that flips at nine
// tenths of any quota, so approaching limits become visible before mutations
// block.
func TestAuditQuotaUsageCountsAndAlarm(t *testing.T) {
	lowLedgers(t)
	s, _, _ := vaultFixture(t)
	defer s.Close()
	ctx := context.Background()

	status, err := s.AuditStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.VaultEventsUsed != 1 || status.IdentityEventsUsed != 0 || status.AuditReceiptsUsed != 0 {
		t.Fatalf("dishonest quota counts: %d/%d/%d", status.VaultEventsUsed, status.IdentityEventsUsed, status.AuditReceiptsUsed)
	}
	if status.QuotaAlarm {
		t.Fatal("alarm below threshold")
	}

	// One event below nine tenths of the vault ledger stays silent.
	if _, err := s.db.Exec(`WITH RECURSIVE n(v) AS (SELECT 1 UNION ALL SELECT v+1 FROM n WHERE v<7372-(SELECT count(*) FROM vault_events)) INSERT INTO vault_events(occurred,actor,subject,job_id,action,accepted) SELECT 1000000000,'local-admin','','','vault.initialized',1 FROM n`); err != nil {
		t.Fatal(err)
	}
	status, err = s.AuditStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.VaultEventsUsed != 7372 || status.QuotaAlarm {
		t.Fatalf("alarm below the threshold: used=%d alarm=%v", status.VaultEventsUsed, status.QuotaAlarm)
	}

	// The threshold itself flips it.
	if _, err := s.db.Exec(`INSERT INTO vault_events(occurred,actor,subject,job_id,action,accepted) VALUES(1000000000,'local-admin','','','vault.initialized',1)`); err != nil {
		t.Fatal(err)
	}
	status, err = s.AuditStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.VaultEventsUsed != 7373 || !status.QuotaAlarm {
		t.Fatalf("alarm must flip at the threshold: used=%d alarm=%v", status.VaultEventsUsed, status.QuotaAlarm)
	}
}

func TestAuditReceiptsQuotaCountAfterAcknowledgement(t *testing.T) {
	s, _, _ := vaultFixture(t)
	defer s.Close()
	ctx := context.Background()
	info, err := s.AuditStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	independent, err := witness.Initialize(ctx, filepath.Join(t.TempDir(), "external"), info.Instance, strings.Repeat("f", 64))
	if err != nil {
		t.Fatal(err)
	}
	defer independent.Close()
	if err = s.PublishAudit(ctx, &directAuditSink{store: independent, fp: strings.Repeat("f", 64)}); err != nil {
		t.Fatal(err)
	}
	status, err := s.AuditStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.AuditReceiptsUsed != 1 {
		t.Fatalf("receipt count dishonest: %d", status.AuditReceiptsUsed)
	}
	if status.QuotaAlarm {
		t.Fatal("alarm below threshold")
	}
}
