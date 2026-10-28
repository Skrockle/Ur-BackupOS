package state

import (
	"context"
	"database/sql"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func dropIdentityTables(t *testing.T, db *sql.DB) {
	t.Helper()
	dropAuditTables(t, db)
	for i := len(vaultTables) - 1; i >= 0; i-- {
		if _, err := db.Exec("DROP TABLE " + vaultTables[i]); err != nil {
			t.Fatal(err)
		}
	}
	for i := len(identityTables) - 1; i >= 0; i-- {
		if _, err := db.Exec("DROP TABLE " + identityTables[i]); err != nil {
			t.Fatal(err)
		}
	}
}

func v2State(t *testing.T) (string, Claim) {
	t.Helper()
	s, dir := testStore(t)
	seed(t, s)
	claim := mustClaim(t, s, time.Now().UTC())
	dropIdentityTables(t, s.db)
	if _, err := s.db.Exec("PRAGMA user_version=2"); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	return dir, claim
}

func TestSchemaTwoMigrationPreservesJobsLocksAndOriginalBackup(t *testing.T) {
	dir, old := v2State(t)
	ctx := context.Background()
	backup := filepath.Join(t.TempDir(), "before-v3")
	if err := Migrate(ctx, dir, backup); err != nil {
		t.Fatal(err)
	}
	previous, err := openVersion(ctx, backup, false, 2)
	if err != nil {
		t.Fatal(err)
	}
	if err = validateVersion(ctx, previous.db, 2); err != nil {
		t.Fatal(err)
	}
	previous.Close()
	current, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer current.Close()
	c := mustClaim(t, current, time.Now().UTC())
	if !c.Reconciling || c.ExecutionID != old.ExecutionID {
		t.Fatal("migration lost active execution/locks")
	}
	if err = current.Enqueue(ctx, Job{ID: "prune", PolicyID: "daily", Kind: "prune"}); err != nil {
		t.Fatal(err)
	}
	if _, err = current.ClaimNext(ctx, time.Now().UTC(), 8, time.Minute); err == nil {
		t.Fatal("migration released protection")
	}
}

func TestIdentityMigrationCrashHelper(t *testing.T) {
	dir := os.Getenv("URBACKUPOS_TEST_IDENTITY_MIGRATION_CRASH")
	if dir == "" {
		return
	}
	ctx := context.Background()
	s, err := openVersion(ctx, dir, false, 2)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = migrateIdentityTx(ctx, tx); err != nil {
		t.Fatal(err)
	}
	if err = validateVersion(ctx, tx, 3); err != nil {
		t.Fatal(err)
	}
	os.Exit(0)
}

func TestIdentityMigrationProcessLossKeepsSchemaTwo(t *testing.T) {
	dir, _ := v2State(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, exe, "-test.run=^TestIdentityMigrationCrashHelper$")
	command.Env = append(os.Environ(), "URBACKUPOS_TEST_IDENTITY_MIGRATION_CRASH="+dir)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("identity migration crash: %v %s", err, output)
	}
	old, err := openVersion(ctx, dir, false, 2)
	if err != nil {
		t.Fatal("partial identity schema survived crash", err)
	}
	old.Close()
	if err = Migrate(ctx, dir, filepath.Join(t.TempDir(), "resume")); err != nil {
		t.Fatal(err)
	}
}

func dropAuditTables(t *testing.T, db *sql.DB) {
	dropPoolTablesDB(t, db)
	t.Helper()
	for _, q := range []string{"ALTER TABLE vault_events RENAME TO current_vault_events", tablesV4["vault_events"], "INSERT INTO vault_events SELECT * FROM current_vault_events", "DROP TABLE current_vault_events"} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}

	for i := len(auditTables) - 1; i >= 0; i-- {
		if _, err := db.Exec("DROP TABLE " + auditTables[i]); err != nil {
			t.Fatal(err)
		}
	}
}

func legacyState(t *testing.T) string {
	t.Helper()
	s, dir := testStore(t)
	seed(t, s)
	dropAuditTables(t, s.db)
	for i := len(vaultTables) - 1; i >= 0; i-- {
		if _, err := s.db.Exec("DROP TABLE " + vaultTables[i]); err != nil {
			t.Fatal(err)
		}
	}
	for _, q := range []string{"DROP TABLE identity_denials", "DROP TABLE identity_events", "DROP TABLE identity_invitations", "DROP TABLE identity_credentials", "DROP TABLE identity_repositories", "DROP TABLE identity_sources", "DROP TABLE identities", "DROP TABLE schedules", "DROP TABLE job_locks", "DROP TABLE job_runs", "PRAGMA user_version=1"} {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestMigrationCrashHelper(t *testing.T) {
	dir := os.Getenv("URBACKUPOS_TEST_MIGRATION_CRASH")
	if dir == "" {
		return
	}
	ctx := context.Background()
	s, err := openVersion(ctx, dir, false, 1)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = migrateJobsTx(ctx, tx); err != nil {
		t.Fatal(err)
	}
	if err = validateVersion(ctx, tx, 2); err != nil {
		t.Fatal(err)
	}
	os.Exit(0) // Lose the process after all DDL/backfill but BEFORE COMMIT.
}

func TestMigrationProcessLossRollsBackAndCanResume(t *testing.T) {
	dir := legacyState(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestMigrationCrashHelper$")
	cmd.Env = append(os.Environ(), "URBACKUPOS_TEST_MIGRATION_CRASH="+dir)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("migration crash: %v %s", err, output)
	}
	s, err := openVersion(ctx, dir, false, 1)
	if err != nil {
		t.Fatal("migration crash changed legacy schema", err)
	}
	s.Close()
	if err = Migrate(ctx, dir, filepath.Join(t.TempDir(), "verified-before")); err != nil {
		t.Fatal("migration could not resume", err)
	}
}

func TestMigrationRequiresIndependentNewVerifiedBackup(t *testing.T) {
	ctx := context.Background()
	dir := legacyState(t)
	if s, err := Open(ctx, dir); err == nil {
		s.Close()
		t.Fatal("automatic migration")
	}
	before, err := os.ReadFile(filepath.Join(dir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := Migrate(ctx, dir, dir); err == nil {
		t.Fatal("migration without new backup")
	}
	after, _ := os.ReadFile(filepath.Join(dir, "state.db"))
	if !reflect.DeepEqual(before, after) {
		t.Fatal("failed prerequisite changed schema")
	}
	backup := filepath.Join(t.TempDir(), "before-migration")
	if err := Migrate(ctx, dir, backup); err != nil {
		t.Fatal(err)
	}
	s, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	snapshot, err := s.Snapshot(ctx)
	if err != nil || len(snapshot.Jobs) != 1 || snapshot.Jobs[0].Kind != "backup" || snapshot.Jobs[0].State != "queued" {
		t.Fatal("lost legacy queue", err)
	}
	legacy, err := openVersion(ctx, backup, false, 1)
	if err != nil {
		t.Fatal("backup is not independent valid schema 1", err)
	}
	defer legacy.Close()
	if err := validateVersion(ctx, legacy.db, 1); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(ctx, dir, filepath.Join(t.TempDir(), "second")); err == nil {
		t.Fatal("repeated migration accepted")
	}
}

func TestMigrationDDLAndBackfillRollbackTogether(t *testing.T) {
	ctx := context.Background()
	dir := legacyState(t)
	s, err := openVersion(ctx, dir, false, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = migrateJobsTx(ctx, tx); err != nil {
		t.Fatal(err)
	}
	if err = tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if err = validateVersion(ctx, s.db, 1); err != nil {
		t.Fatal("rollback retained DDL/backfill/version changes", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err = Migrate(cancelled, dir, filepath.Join(t.TempDir(), "cancelled")); err == nil {
		t.Fatal("cancelled migration accepted")
	}
}
