package state

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/witness"
)

func systemEvents(t *testing.T, s *Store) (out []VaultEvent) {
	t.Helper()
	events, err := s.VaultAudit(context.Background(), LocalVaultCaller())
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		if strings.HasPrefix(e.Action, "system.") {
			out = append(out, e)
		}
	}
	return out
}

func TestSystemChangeNamesActorRefusesOthersAndCountsAReportOnce(t *testing.T) {
	s, _, _ := vaultFixture(t)
	defer s.Close()
	ctx := context.Background()
	admin := VaultCaller{Principal: access.Principal{ID: "chef", Role: access.Administrator}, Fingerprint: strings.Repeat("b", 64), Bootstrap: true}
	operator := VaultCaller{Principal: access.Principal{ID: "bediener", Role: access.BackupOperator, SourceIDs: []string{"alpha"}, RepositoryIDs: []string{"alpha"}}, Fingerprint: strings.Repeat("c", 64), Bootstrap: true}
	change := SystemChange{"network-apply", "static-192-168-1-30-24"}
	if err := s.RequestSystemChange(ctx, admin, change); err != nil {
		t.Fatal(err)
	}
	if s.RequestSystemChange(ctx, operator, change) == nil {
		t.Fatal("accepted without the right")
	}
	for _, bad := range []SystemChange{{}, {"network apply", ""}, {"network-apply", "192.168.1.30/24"}, {strings.Repeat("a", 65), ""}} {
		if s.RequestSystemChange(ctx, admin, bad) == nil || s.CompleteSystemChange(ctx, "chef", bad, true, time.Now()) == nil {
			t.Fatal("free text accepted", bad)
		}
	}
	at := time.Now().Add(-time.Minute)
	saved := SystemChange{"network-saved", change.Detail}
	for i := 0; i < 3; i++ {
		if err := s.CompleteSystemChange(ctx, "chef", saved, true, at); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.CompleteSystemChange(ctx, "chef", saved, true, time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if s.CompleteSystemChange(ctx, "chef", saved, true, time.Now().Add(time.Hour)) == nil {
		t.Fatal("report from the future")
	}
	got := systemEvents(t, s)
	if len(got) != 3 || got[0].Actor != "chef" || !got[0].Accepted || got[0].Subject != "network-apply" || got[0].JobID != change.Detail ||
		got[1].Actor != "bediener" || got[1].Accepted || got[2].Action != "system.completed" || got[2].Occurred.Unix() != at.Unix() {
		t.Fatalf("%+v", got)
	}
	// The independent witness takes the new events over.
	status, err := s.AuditStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	independent, err := witness.Initialize(ctx, filepath.Join(t.TempDir(), "external"), status.Instance, strings.Repeat("d", 64))
	if err != nil {
		t.Fatal(err)
	}
	defer independent.Close()
	if err = s.PublishAudit(ctx, &directAuditSink{store: independent, fp: strings.Repeat("d", 64)}); err != nil {
		t.Fatal(err)
	}
}

func TestSystemChangeNeedsRoomAndNoRecovery(t *testing.T) {
	lowLedgers(t)
	s, _, _ := vaultFixture(t)
	defer s.Close()
	ctx := context.Background()
	change := SystemChange{Subject: "power-restart"}
	if _, err := s.db.Exec("UPDATE vault_config SET recovery_pending=1"); err != nil {
		t.Fatal(err)
	}
	if s.RequestSystemChange(ctx, LocalVaultCaller(), change) == nil || s.CompleteSystemChange(ctx, "chef", change, true, time.Now()) == nil {
		t.Fatal("recorded during recovery")
	}
	if _, err := s.db.Exec("UPDATE vault_config SET recovery_pending=0"); err != nil {
		t.Fatal(err)
	}
	// One place left: enough for an outcome, not for a new request.
	if _, err := s.db.Exec(`WITH RECURSIVE n(v) AS (SELECT 1 UNION ALL SELECT v+1 FROM n WHERE v<8191-(SELECT count(*) FROM vault_events)) INSERT INTO vault_events(occurred,actor,subject,job_id,action,accepted) SELECT 1000000000,'local-admin','','','vault.initialized',1 FROM n`); err != nil {
		t.Fatal(err)
	}
	if s.RequestSystemChange(ctx, LocalVaultCaller(), change) == nil {
		t.Fatal("request without room for its outcome")
	}
	if err := s.CompleteSystemChange(ctx, "chef", change, true, time.Now()); err != nil {
		t.Fatal(err)
	}
}
