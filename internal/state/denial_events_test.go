package state

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/witness"
)

// A failed security-relevant access becomes a bounded, sanitized vault event
// that the independent witness acknowledges. The local counter alone is not an
// externally acknowledged event stream.
func TestIdentityDenialBecomesExternallyAcknowledgedEvent(t *testing.T) {
	s, _, _ := vaultFixture(t)
	defer s.Close()
	ctx := context.Background()

	before, err := s.AuditStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.NoteIdentityDenial(ctx, Denied{}, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	status, err := s.AuditStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.VaultLocal != before.VaultLocal+1 {
		t.Fatalf("denial is not a durable audit event: %d -> %d", before.VaultLocal, status.VaultLocal)
	}

	events, err := s.VaultAudit(ctx, LocalVaultCaller())
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range events {
		if e.Action == "identity.denied" {
			found = true
			if e.Accepted {
				t.Fatal("denial recorded as accepted")
			}
			if e.Subject != DeniedAccess || e.JobID != "" {
				t.Fatal("denial event carries input values")
			}
			if e.Actor != "unverified" {
				t.Fatalf("denial actor not sanitized: %q", e.Actor)
			}
		}
	}
	if !found {
		t.Fatal("denial event missing from audit read")
	}

	independent, err := witness.Initialize(ctx, filepath.Join(t.TempDir(), "external"), status.Instance, strings.Repeat("d", 64))
	if err != nil {
		t.Fatal(err)
	}
	defer independent.Close()
	if err = s.PublishAudit(ctx, &directAuditSink{store: independent, fp: strings.Repeat("d", 64)}); err != nil {
		t.Fatal("denial event not externally acknowledged", err)
	}
	// The acknowledged prefix is archived down to the boundary anchor: only
	// the last published event remains, its sequence unchanged.
	var remaining int
	if err = s.db.QueryRow("SELECT count(*) FROM vault_events").Scan(&remaining); err != nil {
		t.Fatal(err)
	}
	if remaining != 1 {
		t.Fatalf("acknowledged denial events not archived: %d remain", remaining)
	}
	after, err := s.AuditStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if after.VaultLocal != status.VaultLocal {
		t.Fatalf("acknowledged events changed: %d -> %d", status.VaultLocal, after.VaultLocal)
	}
}

func TestDenialEventRespectsRecoveryGateAndCapacity(t *testing.T) {
	lowLedgers(t)
	s, _, _ := vaultFixture(t)
	defer s.Close()
	ctx := context.Background()

	// Recovery state keeps the previous local-only counter behavior: the
	// counter advances, no denial event enters the change ledger.
	if _, err := s.db.Exec("UPDATE vault_config SET recovery_pending=1"); err != nil {
		t.Fatal(err)
	}
	before, err := s.AuditStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.NoteIdentityDenial(ctx, Denied{}, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	after, err := s.AuditStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if after.VaultLocal != before.VaultLocal {
		t.Fatalf("recovery state must not record denial events: %d -> %d", before.VaultLocal, after.VaultLocal)
	}

	// A full change ledger blocks the counter together with the event instead
	// of silently weakening the stream.
	if _, err := s.db.Exec("UPDATE vault_config SET recovery_pending=0"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`WITH RECURSIVE n(v) AS (SELECT 1 UNION ALL SELECT v+1 FROM n WHERE v<8192-(SELECT count(*) FROM vault_events)) INSERT INTO vault_events(occurred,actor,subject,job_id,action,accepted) SELECT 1000000000,'local-admin','','','vault.initialized',1 FROM n`); err != nil {
		t.Fatal(err)
	}
	var denied, lastAt int64
	if err := s.db.QueryRow("SELECT count,last_at FROM identity_denials WHERE id=1").Scan(&denied, &lastAt); err != nil {
		t.Fatal(err)
	}
	if err := s.NoteIdentityDenial(ctx, Denied{}, time.Now().UTC()); err == nil {
		t.Fatal("full ledger must block the denial")
	}
	var blocked, blockedAt int64
	if err := s.db.QueryRow("SELECT count,last_at FROM identity_denials WHERE id=1").Scan(&blocked, &blockedAt); err != nil {
		t.Fatal(err)
	}
	if blocked != denied || blockedAt != lastAt {
		t.Fatal("blocked denial changed the local counter")
	}
}
