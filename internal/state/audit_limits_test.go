package state

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"ur-backupos/internal/access"
	"ur-backupos/internal/witness"
)

func TestAuditLargeLegalLedgersCanRotateInBoundedPrefixes(t *testing.T) {
	lowLedgers(t)
	s, _, _ := vaultFixture(t)
	defer s.Close()
	ctx := context.Background()
	id := strings.Repeat("a", 64)
	cert := testCredential(t, 85, time.Now().UTC())
	if _, err := s.InviteIdentity(ctx, access.Principal{ID: id, Role: access.Administrator}, cert, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE vault_events SET actor=?,subject=?,job_id=?`, id, id, id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`WITH RECURSIVE n(v) AS (SELECT 1 UNION ALL SELECT v+1 FROM n WHERE v<8192-(SELECT count(*) FROM vault_events)) INSERT INTO vault_events(occurred,actor,subject,job_id,action,accepted) SELECT 1000000000,?,?,?,'secret.released',1 FROM n`, id, id, id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`WITH RECURSIVE n(v) AS (SELECT 1 UNION ALL SELECT v+1 FROM n WHERE v<8192-(SELECT count(*) FROM identity_events)) INSERT INTO identity_events(occurred,actor,subject,action) SELECT 1000000000,?,?,'credential.rotation-prepared' FROM n`, id, id); err != nil {
		t.Fatal(err)
	}
	status, err := s.AuditStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	remote, err := witness.Initialize(ctx, filepath.Join(t.TempDir(), "external"), status.Instance, strings.Repeat("b", 64))
	if err != nil {
		t.Fatal(err)
	}
	defer remote.Close()
	sink := &directAuditSink{store: remote, fp: strings.Repeat("b", 64)}
	for n := 0; n < 8; n++ {
		if err = s.PublishAudit(ctx, sink); err != nil {
			t.Fatal("legal full ledgers cannot publish", err)
		}
	}
	head, err := remote.Head(ctx)
	if err != nil || head.VaultThrough != 8192 || head.IdentityThrough != 8192 {
		t.Fatal("incomplete archive", err)
	}
}
func TestAuditSchemaMigrationCrashHelper(t *testing.T) {
	dir := os.Getenv("URBACKUPOS_TEST_AUDIT_CRASH")
	if dir == "" {
		return
	}
	ctx := context.Background()
	s, err := openVersion(ctx, dir, false, 4)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = migrateAuditTx(ctx, tx, ""); err != nil {
		t.Fatal(err)
	}
	if err = validateVersion(ctx, tx, 5); err != nil {
		t.Fatal(err)
	}
	os.Exit(0)
}
func TestAuditMigrationProcessLossKeepsFourAndVaultVersions(t *testing.T) {
	s, dir, _ := vaultFixture(t)
	ctx := context.Background()
	if err := s.PutVaultSecret(ctx, LocalVaultCaller(), secretSpec(), 0, []byte("synthetic-migration")); err != nil {
		t.Fatal(err)
	}
	claim := mustClaim(t, s, time.Now().UTC())
	dropAuditTables(t, s.db)
	if _, err := s.db.Exec("PRAGMA user_version=4"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	limit, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	command := exec.CommandContext(limit, exe, "-test.run=^TestAuditSchemaMigrationCrashHelper$")
	command.Env = append(os.Environ(), "URBACKUPOS_TEST_AUDIT_CRASH="+dir)
	if err = command.Run(); err != nil {
		t.Fatal(err)
	}
	old, err := openVersion(ctx, dir, false, 4)
	if err != nil {
		t.Fatal("partial audit schema survived", err)
	}
	old.Close()
	before := filepath.Join(t.TempDir(), "before")
	if err = Migrate(ctx, dir, before); err != nil {
		t.Fatal(err)
	}
	old, err = openVersion(ctx, before, false, 4)
	if err != nil {
		t.Fatal(err)
	}
	old.Close()
	current, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer current.Close()
	next := mustClaim(t, current, time.Now().UTC())
	if !next.Reconciling || next.ExecutionID != claim.ExecutionID {
		t.Fatal("migration lost execution protection")
	}
	meta, err := current.ListVault(ctx, LocalVaultCaller())
	if err != nil || len(meta) != 1 || meta[0].Version != 1 {
		t.Fatal("migration lost vault metadata", err)
	}
}
