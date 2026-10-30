package state

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestDispatchMigrationRequiresExplicitUpgradeAndRetainsSchemaEightCopy(t *testing.T) {
	s, dir := testStore(t)
	seed(t, s)
	makeSchemaEight(t, s)
	if e := s.Close(); e != nil {
		t.Fatal(e)
	}
	ctx := context.Background()
	if current, e := Open(ctx, dir); e == nil {
		current.Close()
		t.Fatal("old state opened without explicit migration")
	}
	backup := filepath.Join(t.TempDir(), "before-nine")
	if e := Migrate(ctx, dir, backup); e != nil {
		t.Fatal(e)
	}
	current, e := Open(ctx, dir)
	if e != nil {
		t.Fatal(e)
	}
	defer current.Close()
	snapshot, e := current.Snapshot(ctx)
	if e != nil || len(snapshot.Jobs) != 1 || snapshot.Jobs[0].ID != "job-1" {
		t.Fatal("migration changed jobs", e)
	}
	var count int
	if e = current.db.QueryRow("SELECT count(*) FROM agent_dispatches").Scan(&count); e != nil || count != 0 {
		t.Fatal("migration invented dispatches", e)
	}
	original, e := openVersion(ctx, backup, false, 8)
	if e != nil {
		t.Fatal("before-copy no longer schema eight", e)
	}
	original.Close()
}

func TestDispatchMigrationCrashHelper(t *testing.T) {
	dir := os.Getenv("URBACKUPOS_TEST_DISPATCH_CRASH")
	if dir == "" {
		return
	}
	s, e := openVersion(context.Background(), dir, false, 8)
	if e != nil {
		t.Fatal(e)
	}
	tx, e := s.db.Begin()
	if e != nil {
		t.Fatal(e)
	}
	if e = migrateDispatchTx(context.Background(), tx); e != nil {
		t.Fatal(e)
	}
	if e = validateVersion(context.Background(), tx, 9); e != nil {
		t.Fatal(e)
	}
	os.Exit(0)
}
func TestDispatchMigrationProcessLossRollsBack(t *testing.T) {
	s, dir := testStore(t)
	seed(t, s)
	makeSchemaEight(t, s)
	if e := s.Close(); e != nil {
		t.Fatal(e)
	}
	executable, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, "-test.run=^TestDispatchMigrationCrashHelper$")
	cmd.Env = append(os.Environ(), "URBACKUPOS_TEST_DISPATCH_CRASH="+dir)
	if output, e := cmd.CombinedOutput(); e != nil {
		t.Fatalf("migration crash helper: %v %s", e, output)
	}
	original, e := openVersion(context.Background(), dir, false, 8)
	if e != nil {
		t.Fatal("crash damaged original schema", e)
	}
	var tables int
	if e = original.db.QueryRow("SELECT count(*) FROM sqlite_master WHERE name='agent_dispatches'").Scan(&tables); e != nil || tables != 0 {
		t.Fatal("uncommitted dispatch table survived", e)
	}
	original.Close()
	if e = Migrate(context.Background(), dir, filepath.Join(t.TempDir(), "before-resume")); e != nil {
		t.Fatal("migration could not resume", e)
	}
	current, e := Open(context.Background(), dir)
	if e != nil {
		t.Fatal(e)
	}
	current.Close()
}
