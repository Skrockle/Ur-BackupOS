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

func makeSchemaSix(t *testing.T, s *Store) {
	dropPoolTables(t, s)
	t.Helper()
	for _, q := range []string{"ALTER TABLE vault_events RENAME TO current_configuration_events", tablesV6["vault_events"], "INSERT INTO vault_events SELECT * FROM current_configuration_events", "DROP TABLE current_configuration_events", "PRAGMA user_version=6"} {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
}
func TestConfigurationMigrationCrashHelper(t *testing.T) {
	dir := os.Getenv("URBACKUPOS_TEST_CONFIGURATION_CRASH")
	if dir == "" {
		return
	}
	s, err := openVersion(context.Background(), dir, false, 6)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err = migrateConfigurationTx(context.Background(), tx); err != nil {
		t.Fatal(err)
	}
	if err = validateVersion(context.Background(), tx, 7); err != nil {
		t.Fatal(err)
	}
	os.Exit(0)
}
func TestConfigurationSchemaSixMigrationCrashAndVerifiedCopy(t *testing.T) {
	s, dir, _ := vaultFixture(t)
	ctx := context.Background()
	metadata, _ := s.Snapshot(ctx)
	makeSchemaSix(t, s)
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
	command := exec.CommandContext(limit, exe, "-test.run=^TestConfigurationMigrationCrashHelper$")
	command.Env = append(os.Environ(), "URBACKUPOS_TEST_CONFIGURATION_CRASH="+dir)
	if out, err := command.CombinedOutput(); err != nil {
		t.Fatalf("crash: %v %s", err, out)
	}
	afterCrash, _ := privatefs.ReadPrivate(filepath.Join(dir, "state.db"), maxDatabaseBytes)
	if !bytes.Equal(before, afterCrash) {
		t.Fatal("crash changed original database")
	}
	old, err := openVersion(ctx, dir, false, 6)
	if err != nil {
		t.Fatal("crash damaged original", err)
	}
	old.Close()
	copyPath := filepath.Join(t.TempDir(), "before-seven")
	if err = Migrate(ctx, dir, copyPath); err != nil {
		t.Fatal(err)
	}
	backup, err := openVersion(ctx, copyPath, false, 6)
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
	if err = migrated.CreateConfiguration(ctx, LocalVaultCaller(), Configuration{Source: &Source{ID: "after-seven", Kind: "qnap"}}); err != nil {
		t.Fatal("migrated action rejected", err)
	}
}
