package state

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"ur-backupos/internal/access"
	"ur-backupos/internal/witness"
)

func TestConfigurationAtomicPlanAuditQuotaAndRecovery(t *testing.T) {
	lowLedgers(t)
	s, _, _ := vaultFixture(t)
	ctx := context.Background()
	c := LocalVaultCaller()
	if err := s.CreateConfiguration(ctx, c, Configuration{Source: &Source{ID: "nas-new", Kind: "qnap"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateConfiguration(ctx, c, Configuration{Target: &Target{ID: "archive-new", Kind: "usb"}}); err != nil {
		t.Fatal(err)
	}
	plan := Configuration{Policy: &Policy{ID: "nightly", SourceID: "nas-new", TargetID: "archive-new"}, Schedule: &Schedule{ID: "nightly", PolicyID: "nightly", Zone: "Europe/Berlin", Hour: 2, Minute: 30}}
	if err := s.CreateConfiguration(ctx, c, plan); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateConfiguration(ctx, c, plan); err == nil {
		t.Fatal("duplicate overwrote plan")
	}
	events, err := s.VaultAudit(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	accepted := 0
	for _, e := range events {
		if e.Action == "configuration.plan-created" && e.Accepted {
			accepted++
		}
	}
	if accepted != 1 {
		t.Fatal("creation audit", accepted)
	}
	bad := Configuration{Policy: &Policy{ID: "bad-plan", SourceID: "nas-new", TargetID: "archive-new"}, Schedule: &Schedule{ID: "bad-plan", PolicyID: "bad-plan", Zone: "not-a-zone", Hour: 4}}
	if err = s.CreateConfiguration(ctx, c, bad); err == nil {
		t.Fatal("invalid schedule accepted")
	}
	var count int
	s.db.QueryRow("SELECT count(*) FROM policies WHERE id='bad-plan'").Scan(&count)
	if count != 0 {
		t.Fatal("partial plan committed")
	}
	beforeRecovery, _ := s.VaultAudit(ctx, c)
	if _, err = s.db.Exec("UPDATE vault_config SET recovery_pending=1"); err != nil {
		t.Fatal(err)
	}
	if err = s.CreateConfiguration(ctx, c, Configuration{Source: &Source{ID: "quarantine", Kind: "linux"}}); err == nil {
		t.Fatal("recovery mutation")
	}
	afterRecovery, _ := s.VaultAudit(ctx, c)
	if len(afterRecovery) != len(beforeRecovery) {
		t.Fatal("recovery wrote denial event")
	}
	s.db.Exec("UPDATE vault_config SET recovery_pending=0")
	// Exhaust the ledger without publishing: object must roll back, not bypass audit.
	// One transaction: a commit per row takes minutes on a busy disk.
	fill, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	for i := len(events) + 1; i <= int(maxVaultEvents); i++ {
		// Bounded synthetic insert, no credentials or real backend.
		if _, err = fill.Exec("INSERT OR IGNORE INTO vault_events VALUES(?,1900000000,'local-admin','', '', 'browser.login',1)", i); err != nil {
			t.Fatal(err)
		}
	}
	if err = fill.Commit(); err != nil {
		t.Fatal(err)
	}

	if err = s.CreateConfiguration(ctx, c, Configuration{Source: &Source{ID: "quota", Kind: "linux"}}); err == nil {
		t.Fatal("write without durable audit")
	}
	s.db.QueryRow("SELECT count(*) FROM sources WHERE id='quota'").Scan(&count)
	if count != 0 {
		t.Fatal("quota bypass")
	}
}

func TestConfigurationDeniesForgedAndRevokedCaller(t *testing.T) {
	s, _, _ := vaultFixture(t)
	ctx := context.Background()
	forged := VaultCaller{Principal: access.Principal{ID: "operator", Role: access.BackupOperator, SourceIDs: []string{"host"}, RepositoryIDs: []string{"repo"}}, Fingerprint: string(make([]byte, 64)), Bootstrap: true}
	if s.CreateConfiguration(ctx, forged, Configuration{Source: &Source{ID: "escape", Kind: "linux"}}) == nil {
		t.Fatal("operator created source")
	}
	// Failed transaction must not leave a new object.
	var count int
	if err := s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, "SELECT count(*) FROM sources WHERE id='escape'").Scan(&count)
	}); err != nil || count != 0 {
		t.Fatal("denial wrote object")
	}
}

func TestConfigurationScheduleQuotaRollsBackPlan(t *testing.T) {
	s, _, _ := vaultFixture(t)
	ctx := context.Background()
	for i := 0; i < maxSchedules; i++ {
		if err := s.CreateSchedule(ctx, Schedule{ID: fmt.Sprintf("schedule-%02d", i), PolicyID: "daily", Zone: "UTC", Hour: 3}); err != nil {
			t.Fatal(err)
		}
	}
	change := Configuration{Policy: &Policy{ID: "too-many", SourceID: "nas-1", TargetID: "local-1"}, Schedule: &Schedule{ID: "too-many", PolicyID: "too-many", Zone: "UTC", Hour: 4}}
	if s.CreateConfiguration(ctx, LocalVaultCaller(), change) == nil {
		t.Fatal("quota admitted new schedule")
	}
	var count int
	if err := s.db.QueryRow("SELECT count(*) FROM policies WHERE id='too-many'").Scan(&count); err != nil || count != 0 {
		t.Fatal("partial plan survived schedule rejection", err)
	}
}

func TestConfigurationReauthenticatesRevokedManagedAdmin(t *testing.T) {
	s, _, _ := vaultFixture(t)
	ctx := context.Background()
	now := time.Now().UTC()
	cert := testCredential(t, 51, now)
	p := access.Principal{ID: "managed-admin", Role: access.Administrator}
	invite, err := s.InviteIdentity(ctx, p, cert, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.EnrollIdentity(ctx, invite, cert, now); err != nil {
		t.Fatal(err)
	}
	caller := VaultCaller{Principal: p, Fingerprint: cert.Fingerprint()}
	if err = s.CreateConfiguration(ctx, caller, Configuration{Source: &Source{ID: "before-revoke", Kind: "linux"}}); err != nil {
		t.Fatal(err)
	}
	if err = s.RevokeIdentity(ctx, p.ID, now); err != nil {
		t.Fatal(err)
	}
	if s.CreateConfiguration(ctx, caller, Configuration{Source: &Source{ID: "after-revoke", Kind: "linux"}}) == nil {
		t.Fatal("revoked cached admin wrote configuration")
	}
}
func TestConfigurationAuditPublishesToIndependentWitness(t *testing.T) {
	s, _, _ := vaultFixture(t)
	ctx := context.Background()
	if err := s.CreateConfiguration(ctx, LocalVaultCaller(), Configuration{Source: &Source{ID: "witness-source", Kind: "qnap"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateJobPool(ctx, LocalVaultCaller(), testPool()); err != nil {
		t.Fatal(err)
	}
	info, err := s.AuditStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	remote, err := witness.Initialize(ctx, filepath.Join(t.TempDir(), "external"), info.Instance, strings.Repeat("b", 64))
	if err != nil {
		t.Fatal(err)
	}
	defer remote.Close()
	if err = s.PublishAudit(ctx, &directAuditSink{store: remote, fp: strings.Repeat("b", 64)}); err != nil {
		t.Fatal("new action not archived", err)
	}
	head, err := remote.Head(ctx)
	if err != nil || head.VaultThrough != 3 {
		t.Fatal("configuration not independently acknowledged", err)
	}
}
