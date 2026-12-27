package state

import (
	"context"
	"database/sql"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"ur-backupos/internal/access"
	"ur-backupos/internal/witness"
)

func TestBrowserEventNeverAcceptsLocalOwnerOrCallerAction(t *testing.T) {
	s, _, _ := vaultFixture(t)
	defer s.Close()
	if s.RecordBrowserEvent(context.Background(), LocalVaultCaller(), "browser.login") == nil {
		t.Fatal("local owner accepted as browser")
	}
	if s.RecordBrowserEvent(context.Background(), LocalVaultCaller(), "secret.released") == nil {
		t.Fatal("arbitrary audit action accepted")
	}
}

func TestBrowserAuditSubjectCollisionCannotDiscloseGlobalEventsToAuditor(t *testing.T) {
	s, _, _ := vaultFixture(t)
	defer s.Close()
	ctx := context.Background()
	m := secretSpec()
	m.ID = "foreign-admin"
	if err := s.PutVaultSecret(ctx, LocalVaultCaller(), m, 0, []byte("synthetic")); err != nil {
		t.Fatal(err)
	}
	admin := VaultCaller{Principal: access.Principal{ID: m.ID, Role: access.Administrator}, Fingerprint: strings.Repeat("b", 64), Bootstrap: true}
	if err := s.RecordBrowserEvent(ctx, admin, "browser.login"); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateConfiguration(ctx, LocalVaultCaller(), Configuration{Source: &Source{ID: m.ID, Kind: "qnap"}}); err != nil {
		t.Fatal(err)
	}
	auditor := VaultCaller{Principal: access.Principal{ID: "auditor", Role: access.Auditor, SourceIDs: []string{m.SourceID}, RepositoryIDs: []string{m.RepositoryID}}, Fingerprint: strings.Repeat("c", 64), Bootstrap: true}
	events, err := s.VaultAudit(ctx, auditor)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		if strings.HasPrefix(e.Action, "browser.") || strings.HasPrefix(e.Action, "configuration.") {
			t.Fatal("global login leaked through coincident secret ID")
		}
	}
}

func TestIssuerAuditFailureOutcomeQuotaAndIndependentPublication(t *testing.T) {
	lowLedgers(t)
	s, _, _ := vaultFixture(t)
	defer s.Close()
	ctx := context.Background()
	destination := filepath.Join(t.TempDir(), "never-created")
	if s.AuditedPKI(ctx, "ca", "", "", "", destination, "missing-recipient") == nil {
		t.Fatal("invalid issuer input succeeded")
	}
	events, err := s.VaultAudit(ctx, LocalVaultCaller())
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 3 || events[1].Action != "pki.ca-prepared" || events[2].Action != "pki.ca-completed" || events[2].Accepted || events[2].JobID != events[1].Subject {
		t.Fatal("missing durable failed operation")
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
		t.Fatal("issuer actions not accepted by witness", err)
	}
	if _, err = s.db.Exec(`WITH RECURSIVE n(v) AS (SELECT 1 UNION ALL SELECT v+1 FROM n WHERE v<8191-(SELECT count(*) FROM vault_events)) INSERT INTO vault_events(occurred,actor,subject,job_id,action,accepted) SELECT 1000000000,'local-admin','','','pki.ca-prepared',1 FROM n`); err != nil {
		t.Fatal(err)
	}
	before, _ := s.VaultAudit(ctx, LocalVaultCaller())
	if s.AuditedPKI(ctx, "ca", "", "", "", destination, "missing-recipient") == nil {
		t.Fatal("issuer passed completion capacity")
	}
	after, _ := s.VaultAudit(ctx, LocalVaultCaller())
	if len(before) != len(after) {
		t.Fatal("partial preparation at quota")
	}
	if _, err = os.Stat(destination); !os.IsNotExist(err) {
		t.Fatal("quota rejection touched destination")
	}
}

func makeSchemaFive(t *testing.T, s *Store) {
	dropPoolTables(t, s)
	t.Helper()
	for _, q := range []string{"ALTER TABLE vault_events RENAME TO current_vault_events", tablesV5["vault_events"], "INSERT INTO vault_events SELECT * FROM current_vault_events", "DROP TABLE current_vault_events", "PRAGMA user_version=5"} {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
}
func TestSecuritySchemaMigrationCrashHelper(t *testing.T) {
	dir := os.Getenv("URBACKUPOS_TEST_SECURITY_CRASH")
	if dir == "" {
		return
	}
	s, err := openVersion(context.Background(), dir, false, 5)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := s.db.BeginTx(context.Background(), &sql.TxOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err = migrateSecurityTx(context.Background(), tx); err != nil {
		t.Fatal(err)
	}
	if err = validateVersion(context.Background(), tx, 6); err != nil {
		t.Fatal(err)
	}
	os.Exit(0)
}

func TestIssuerProcessLossHelper(t *testing.T) {
	dir := os.Getenv("URBACKUPOS_TEST_ISSUER_CRASH")
	if dir == "" {
		return
	}
	s, err := Open(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	_ = s.auditedPKI(context.Background(), "issue", func() (string, error) { os.Exit(0); return "", nil })
	t.Fatal("issuer crash callback was not reached")
}
func TestIssuerProcessLossRetainsPreparationWithoutInventedCompletion(t *testing.T) {
	s, dir, _ := vaultFixture(t)
	s.Close()
	ctx := context.Background()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	limit, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	command := exec.CommandContext(limit, exe, "-test.run=^TestIssuerProcessLossHelper$")
	command.Env = append(os.Environ(), "URBACKUPOS_TEST_ISSUER_CRASH="+dir)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("issuer process loss: %v %s", err, output)
	}
	reopened, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	events, err := reopened.VaultAudit(ctx, LocalVaultCaller())
	if err != nil || len(events) != 2 || events[1].Action != "pki.issue-prepared" {
		t.Fatal("preparation not durable before issuer callback", err)
	}
}
func TestSchemaFiveMigrationCrashAndVerifiedBackup(t *testing.T) {
	s, dir, _ := vaultFixture(t)
	ctx := context.Background()
	before, _ := s.AuditStatus(ctx)
	makeSchemaFive(t, s)
	s.Close()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	limit, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	command := exec.CommandContext(limit, exe, "-test.run=^TestSecuritySchemaMigrationCrashHelper$")
	command.Env = append(os.Environ(), "URBACKUPOS_TEST_SECURITY_CRASH="+dir)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("migration crash helper: %v %s", err, output)
	}
	old, err := openVersion(ctx, dir, false, 5)
	if err != nil {
		t.Fatal("uncommitted migration survived", err)
	}
	old.Close()
	backup := filepath.Join(t.TempDir(), "before")
	if err = Migrate(ctx, dir, backup); err != nil {
		t.Fatal(err)
	}
	original, err := openVersion(ctx, backup, false, 5)
	if err != nil {
		t.Fatal("backup not original schema", err)
	}
	original.Close()
	current, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer current.Close()
	after, err := current.AuditStatus(ctx)
	if err != nil || before.Instance != after.Instance || before.Epoch != after.Epoch {
		t.Fatal("audit identity changed in migration", err)
	}
}
