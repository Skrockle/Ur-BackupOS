package state

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"time"
	"ur-backupos/internal/privatefs"
)

func TestPoolMigrationCrashHelper(t *testing.T) {
	dir := os.Getenv("URBACKUPOS_TEST_POOL_CRASH")
	if dir == "" {
		return
	}
	s, err := openVersion(context.Background(), dir, false, 7)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err = migratePoolsTx(context.Background(), tx); err != nil {
		t.Fatal(err)
	}
	if err = validateVersion(context.Background(), tx, 8); err != nil {
		t.Fatal(err)
	}
	os.Exit(0)
}
func TestPoolSchemaSevenMigrationCrashAndVerifiedCopy(t *testing.T) {
	s, dir, _ := vaultFixture(t)
	ctx := context.Background()
	metadata, _ := s.Snapshot(ctx)
	makeSchemaSeven(t, s)
	s.Close()
	if current, err := Open(ctx, dir); err == nil {
		current.Close()
		t.Fatal("silently opened/migrated old schema")
	}
	before, err := privatefs.ReadPrivate(filepath.Join(dir, "state.db"), maxDatabaseBytes)
	if err != nil {
		t.Fatal(err)
	}
	exe, _ := os.Executable()
	limit, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	command := exec.CommandContext(limit, exe, "-test.run=^TestPoolMigrationCrashHelper$")
	command.Env = append(os.Environ(), "URBACKUPOS_TEST_POOL_CRASH="+dir)
	if out, err := command.CombinedOutput(); err != nil {
		t.Fatalf("crash: %v %s", err, out)
	}
	afterCrash, _ := privatefs.ReadPrivate(filepath.Join(dir, "state.db"), maxDatabaseBytes)
	if !bytes.Equal(before, afterCrash) {
		t.Fatal("crash changed original database")
	}
	old, err := openVersion(ctx, dir, false, 7)
	if err != nil {
		t.Fatal("crash damaged original", err)
	}
	old.Close()
	copyPath := filepath.Join(t.TempDir(), "before-eight")
	if err = Migrate(ctx, dir, copyPath); err != nil {
		t.Fatal(err)
	}
	backup, err := openVersion(ctx, copyPath, false, 7)
	if err != nil {
		t.Fatal("unverified copy", err)
	}
	copied, err := backup.Snapshot(ctx)
	backup.Close()
	if err != nil || !reflect.DeepEqual(metadata, copied) {
		t.Fatal("migration copy lost metadata", err)
	}
	migrated, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer migrated.Close()
	if err = migrated.CreateConfiguration(ctx, LocalVaultCaller(), Configuration{Source: &Source{ID: "after-eight", Kind: "qnap"}}); err != nil {
		t.Fatal("migrated action rejected", err)
	}
}
