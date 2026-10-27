package state

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func legacyState(t *testing.T) string {
	t.Helper()
	s, dir := testStore(t)
	seed(t, s)
	for _, q := range []string{"DROP TABLE schedules", "DROP TABLE job_locks", "DROP TABLE job_runs", "PRAGMA user_version=1"} {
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
