package state

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRestoreSnapshotRefusesRunningController(t *testing.T) {
	s, dir := testStore(t)
	backup := filepath.Join(t.TempDir(), "snap")
	if err := s.Backup(context.Background(), backup); err != nil {
		t.Fatal(err)
	}
	if err := RestoreSnapshot(context.Background(), dir, backup, SchemaVersion); err == nil {
		t.Fatal("restore while the state is open")
	}
}

func TestRestoreSnapshotReplacesNewerState(t *testing.T) {
	s, dir := testStore(t)
	backup := filepath.Join(t.TempDir(), "snap")
	if err := s.Backup(context.Background(), backup); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("CREATE TABLE after_snapshot(x INTEGER)"); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := RestoreSnapshot(context.Background(), dir, backup, SchemaVersion); err != nil {
		t.Fatal(err)
	}
	r, err := Open(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	var n int
	if err = r.db.QueryRow("SELECT count(*) FROM sqlite_schema WHERE name='after_snapshot'").Scan(&n); err != nil || n != 0 {
		t.Fatal("newer table survived the restore", n, err)
	}
	entries, _ := os.ReadDir(dir)
	var kept bool
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "state.db.replaced-") && !strings.HasSuffix(e.Name(), "-wal") && !strings.HasSuffix(e.Name(), "-shm") {
			kept = true
		}
		if e.Name() == "state.db.restore" {
			t.Fatal("restore staging file left behind")
		}
	}
	if !kept {
		t.Fatal("replaced database not kept for diagnosis")
	}
}

func TestRestoreSnapshotRejectsBadInputsAndKeepsLiveState(t *testing.T) {
	s, dir := testStore(t)
	backup := filepath.Join(t.TempDir(), "snap")
	if err := s.Backup(context.Background(), backup); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(filepath.Join(dir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if RestoreSnapshot(ctx, dir, backup, 0) == nil || RestoreSnapshot(ctx, dir, backup, SchemaVersion+1) == nil {
		t.Fatal("bad schema accepted")
	}
	if RestoreSnapshot(ctx, dir, backup, SchemaVersion-1) == nil {
		t.Fatal("snapshot accepted under a wrong schema version")
	}
	if RestoreSnapshot(ctx, dir, filepath.Join(dir, "inside"), SchemaVersion) == nil {
		t.Fatal("snapshot inside the state directory accepted")
	}
	bad := filepath.Join(t.TempDir(), "bad")
	if err = os.Mkdir(bad, 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(bad, "state.db"), []byte("SQLite format 3\x00garbage"), 0600); err != nil {
		t.Fatal(err)
	}
	if RestoreSnapshot(ctx, dir, bad, SchemaVersion) == nil {
		t.Fatal("corrupt snapshot accepted")
	}
	after, err := os.ReadFile(filepath.Join(dir, "state.db"))
	if err != nil || string(after) != string(before) {
		t.Fatal("live state changed by a rejected restore", err)
	}
}

func TestRestoreSnapshotCompletesInterruptedRestore(t *testing.T) {
	s, dir := testStore(t)
	backup := filepath.Join(t.TempDir(), "snap")
	if err := s.Backup(context.Background(), backup); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	// Crash between the two renames: no state.db, a staged state.db.restore.
	data, _ := os.ReadFile(filepath.Join(backup, "state.db"))
	if err := os.WriteFile(filepath.Join(dir, "state.db.restore"), data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(dir, "state.db"), filepath.Join(dir, "state.db.replaced-1")); err != nil {
		t.Fatal(err)
	}
	if err := RestoreSnapshot(context.Background(), dir, backup, SchemaVersion); err != nil {
		t.Fatal(err)
	}
	r, err := Open(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	r.Close()
}

func TestRestoreSnapshotSetsAsideStaleWALAfterInterruptedRestore(t *testing.T) {
	s, dir := testStore(t)
	backup := filepath.Join(t.TempDir(), "snap")
	if err := s.Backup(context.Background(), backup); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(backup, "state.db"))
	// Crash after state.db was set aside but before its WAL/SHM were.
	if err := os.WriteFile(filepath.Join(dir, "state.db.restore"), data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(dir, "state.db"), filepath.Join(dir, "state.db.replaced-1")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"state.db-wal", "state.db-shm"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("newer frames"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := RestoreSnapshot(context.Background(), dir, backup, SchemaVersion); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"state.db-wal", "state.db-shm"} {
		if got, err := os.ReadFile(filepath.Join(dir, name)); err == nil && string(got) == "newer frames" {
			t.Fatal("stale", name, "left next to the restored database")
		}
	}
	entries, _ := os.ReadDir(dir)
	var kept int
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "state.db.replaced-") && (strings.HasSuffix(e.Name(), "-wal") || strings.HasSuffix(e.Name(), "-shm")) {
			kept++
		}
	}
	if kept != 2 {
		t.Fatal("stale WAL/SHM not kept aside", kept)
	}
	r, err := Open(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	r.Close()
}

func TestRestoreSnapshotIgnoresStagedFileOfAnotherSnapshot(t *testing.T) {
	s, dir := testStore(t)
	ctx := context.Background()
	a := filepath.Join(t.TempDir(), "a")
	if err := s.Backup(ctx, a); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	dataA, _ := os.ReadFile(filepath.Join(a, "state.db"))
	// A staged file of some other snapshot (here: different bytes) must not be installed.
	other := append(append([]byte{}, dataA...), 0)
	if err := os.WriteFile(filepath.Join(dir, "state.db.restore"), other, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(dir, "state.db"), filepath.Join(dir, "state.db.replaced-1")); err != nil {
		t.Fatal(err)
	}
	if err := RestoreSnapshot(ctx, dir, a, SchemaVersion); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "state.db"))
	if err != nil || string(got) != string(dataA) {
		t.Fatal("staged file of another snapshot was installed", err)
	}
}
