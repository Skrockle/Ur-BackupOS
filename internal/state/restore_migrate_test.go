package state

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
	"ur-backupos/internal/testsupport"
)

func makeSchemaTen(t *testing.T, s *Store) {
	t.Helper()
	dropRestoreForLegacy(t, s.db)
	if _, err := s.db.Exec("PRAGMA user_version=10"); err != nil {
		t.Fatal(err)
	}
}
func TestRestoreMigrationCrashHelper(t *testing.T) {
	dir := os.Getenv("URBACKUPOS_RESTORE_MIGRATION_CRASH")
	if dir == "" {
		return
	}
	ctx := context.Background()
	s, err := openVersion(ctx, dir, false, 10)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := migrateRestoreRequestsTx(ctx, tx); err != nil {
		t.Fatal(err)
	}
	if err := validateVersion(ctx, tx, 11); err != nil {
		t.Fatal(err)
	}
	os.Exit(0)
}
func TestRestoreSchemaTenExplicitMigrationKeepsLegacyJobsAndVerifiedCopy(t *testing.T) {
	s, dir, r, b := restoreRequestFixture(t)
	ctx := context.Background()
	if err := s.Enqueue(ctx, Job{ID: "legacy-restore", PolicyID: "daily", Kind: "restore"}); err != nil {
		t.Fatal(err)
	}
	makeSchemaTen(t, s)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if opened, err := Open(ctx, dir); err == nil {
		opened.Close()
		t.Fatal("Open silently migrated ten")
	}
	before, err := os.ReadFile(filepath.Join(dir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	limit, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	command := exec.CommandContext(limit, self, "-test.run=^TestRestoreMigrationCrashHelper$")
	command.Env = append(os.Environ(), "URBACKUPOS_RESTORE_MIGRATION_CRASH="+dir)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("migration crash: %v %s", err, output)
	}
	after, err := os.ReadFile(filepath.Join(dir, "state.db"))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("uncommitted migration changed original", err)
	}
	backup := filepath.Join(testsupport.TempDir(t), "before-eleven")
	if err := Migrate(ctx, dir, backup); err != nil {
		t.Fatal(err)
	}
	old, err := openVersion(ctx, backup, false, 10)
	if err != nil {
		t.Fatal("before-copy is not schema ten", err)
	}
	old.Close()
	current, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer current.Close()
	var count int
	if current.db.QueryRow("SELECT count(*) FROM restore_requests").Scan(&count) != nil || count != 0 {
		t.Fatal("legacy restore acquired invented intent")
	}
	if err := current.CreateRestoreRequest(ctx, LocalVaultCaller(), r, b); err != nil {
		t.Fatal("migrated owner cannot bind new intent", err)
	}
	if _, err := current.RestoreRequest(ctx, LocalVaultCaller(), r.ID); err != nil {
		t.Fatal(err)
	}
}
