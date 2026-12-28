package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"modernc.org/sqlite"
)

func testStore(t *testing.T) (*Store, string) {
	t.Helper()
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("native state lock/ACL qualification pending")
	}
	dir := filepath.Join(t.TempDir(), "state")
	s, err := Initialize(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, dir
}

func TestStateCrashHelper(t *testing.T) {
	dir := os.Getenv("URBACKUPOS_TEST_CRASH_STATE")
	if dir == "" {
		return
	}
	s, err := Initialize(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.CreateSource(context.Background(), Source{ID: "confirmed", Kind: "linux"}); err != nil {
		t.Fatal(err)
	}
	tx, err := s.db.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec("INSERT INTO sources(id,kind) VALUES('uncommitted','linux')"); err != nil {
		t.Fatal(err)
	}
	// Exit immediately: neither transaction rollback nor Store.Close runs.
	// This models process loss, not a physical power failure or broken disk.
	os.Exit(0)
}

func TestAbruptProcessExitKeepsOnlyConfirmedState(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("state platform unqualified")
	}
	dir := filepath.Join(t.TempDir(), "crashed")
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, "-test.run=^TestStateCrashHelper$")
	cmd.Env = append(os.Environ(), "URBACKUPOS_TEST_CRASH_STATE="+dir)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("crash helper: %v %s", err, output)
	}
	s, err := Open(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	snapshot, err := s.Snapshot(context.Background())
	if err != nil || len(snapshot.Sources) != 1 || snapshot.Sources[0].ID != "confirmed" {
		t.Fatalf("crash recovery: %+v %v", snapshot, err)
	}
}

func TestDirectoryNamesCannotInjectSQLiteURIParameters(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("state platform unqualified")
	}
	dir := filepath.Join(t.TempDir(), "state ?mode=memory#fragment")
	s, err := Initialize(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	seed(t, s)
	s.Close()
	s, err = Open(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err := s.Snapshot(context.Background())
	if err != nil || len(got.Jobs) != 1 {
		t.Fatal("URI characters changed persistent database identity", err)
	}
}

func TestUntrustedWritableAncestorsAreRejectedBeforeCreation(t *testing.T) {
	s, _ := testStore(t)
	shared := filepath.Join(t.TempDir(), "shared")
	if err := os.Mkdir(shared, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(shared, 0777); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	dest := filepath.Join(shared, "state")
	if created, err := Initialize(ctx, dest); err == nil {
		created.Close()
		t.Fatal("state created under writable untrusted ancestor")
	}
	if _, err := os.Lstat(dest); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("rejected initial state created files")
	}
	if err := s.Backup(ctx, filepath.Join(shared, "backup")); err == nil {
		t.Fatal("backup allowed unsafe ancestor")
	}
}

type cancelDuringBackup struct {
	*sqlite.Backup
	cancel   context.CancelFunc
	finished bool
}

func (b *cancelDuringBackup) Step(int32) (bool, error) {
	more, err := b.Backup.Step(1)
	b.cancel()
	return more, err
}
func (b *cancelDuringBackup) Finish() error { b.finished = true; return b.Backup.Finish() }

func TestCancellationDuringNativeBackupFinishesAndRollsBack(t *testing.T) {
	s, _ := testStore(t)
	seed(t, s)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	conn, err := s.db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	dest := filepath.Join(t.TempDir(), "partial.db")
	err = conn.Raw(func(raw any) error {
		actual, err := raw.(interface {
			NewBackup(string) (*sqlite.Backup, error)
		}).NewBackup(dest)
		if err != nil {
			return err
		}
		probe := &cancelDuringBackup{Backup: actual, cancel: cancel}
		err = runBackup(ctx, probe, nil)
		if !errors.Is(err, context.Canceled) || !probe.finished {
			t.Fatalf("active cancellation not handled: %v %v", err, probe.finished)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	check, err := sql.Open("sqlite", dest)
	if err != nil {
		t.Fatal(err)
	}
	defer check.Close()
	var count int
	if err = check.QueryRow("SELECT count(*) FROM sqlite_schema WHERE name='sources'").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatal("cancelled native backup committed source schema")
	}
}

func seed(t *testing.T, s *Store) {
	t.Helper()
	ctx := context.Background()
	for _, err := range []error{
		s.CreateSource(ctx, Source{ID: "nas-1", Kind: "qnap"}),
		s.CreateTarget(ctx, Target{ID: "local-1", Kind: "local"}),
		s.CreatePolicy(ctx, Policy{ID: "daily", SourceID: "nas-1", TargetID: "local-1"}),
		s.Enqueue(ctx, Job{ID: "job-1", PolicyID: "daily"}),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestStatePersistsAcrossReopen(t *testing.T) {
	s, dir := testStore(t)
	seed(t, s)
	before, err := s.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(before.Jobs) != 1 || before.Jobs[0].State != "queued" {
		t.Fatalf("wrong initial job state: %+v", before)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	after, err := s.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("state changed after reopen: %+v", after)
	}
	var journal string
	var sync, fk int
	if err := s.db.QueryRow("PRAGMA journal_mode").Scan(&journal); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow("PRAGMA synchronous").Scan(&sync); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow("PRAGMA foreign_keys").Scan(&fk); err != nil {
		t.Fatal(err)
	}
	if journal != "wal" || sync != 2 || fk != 1 {
		t.Fatalf("protection settings: %s %d %d", journal, sync, fk)
	}
}

func TestReferencesAndInvalidRecordsAreAtomic(t *testing.T) {
	s, _ := testStore(t)
	seed(t, s)
	ctx := context.Background()
	before, _ := s.Snapshot(ctx)
	for _, err := range []error{
		s.CreateSource(ctx, Source{ID: "../../escape", Kind: "qnap"}),
		s.CreateSource(ctx, Source{ID: "bad", Kind: "unknown"}),
		s.CreateSource(ctx, Source{ID: strings.Repeat("a", 65), Kind: "linux"}),
		s.CreateTarget(ctx, Target{ID: "bad", Kind: "shell"}),
		s.CreatePolicy(ctx, Policy{ID: "orphan", SourceID: "missing", TargetID: "local-1"}),
		s.Enqueue(ctx, Job{ID: "orphan", PolicyID: "missing"}),
		s.Enqueue(ctx, Job{ID: "forged", PolicyID: "daily", State: "succeeded"}),
		s.CreateSource(ctx, Source{ID: "nas-1", Kind: "qnap"}),
	} {
		if err == nil {
			t.Fatal("invalid mutation accepted")
		}
	}
	after, _ := s.Snapshot(ctx)
	if !reflect.DeepEqual(before, after) {
		t.Fatal("failed mutations changed state")
	}
	ctx, cancel := context.WithCancel(ctx)
	cancel()
	if err := s.CreateSource(ctx, Source{ID: "cancelled", Kind: "linux"}); err == nil {
		t.Fatal("cancelled write accepted")
	}
}

func TestOpenNeverInitializesMissingOrReplacesForeignState(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("native state only")
	}
	ctx := context.Background()
	root := t.TempDir()
	dir := filepath.Join(root, "missing")
	if _, err := Open(ctx, dir); err == nil {
		t.Fatal("missing state initialized")
	}
	if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("missing directory created")
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("CREATE TABLE unrelated(value TEXT); INSERT INTO unrelated VALUES ('keep')"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	_ = os.Chmod(filepath.Join(dir, "state.db"), 0600)
	before, _ := os.ReadFile(filepath.Join(dir, "state.db"))
	if _, err := Open(ctx, dir); err == nil {
		t.Fatal("foreign database accepted")
	}
	after, _ := os.ReadFile(filepath.Join(dir, "state.db"))
	if !reflect.DeepEqual(before, after) {
		t.Fatal("foreign state altered")
	}
}

func TestFutureAndTamperedSchemasAreRejected(t *testing.T) {
	for _, alter := range []string{"PRAGMA user_version=999", "ALTER TABLE sources ADD COLUMN injected TEXT", "PRAGMA journal_mode=DELETE; PRAGMA page_size=8192; VACUUM"} {
		t.Run(alter, func(t *testing.T) {
			s, dir := testStore(t)
			seed(t, s)
			if _, err := s.db.Exec(alter); err != nil {
				t.Fatal(err)
			}
			s.Close()
			before, _ := os.ReadFile(filepath.Join(dir, "state.db"))
			if _, err := Open(context.Background(), dir); err == nil {
				t.Fatal("incompatible state accepted")
			}
			after, _ := os.ReadFile(filepath.Join(dir, "state.db"))
			if !reflect.DeepEqual(before, after) {
				t.Fatal("incompatible database changed")
			}
		})
	}
}

func TestExclusiveLockAndPrivatePaths(t *testing.T) {
	s, dir := testStore(t)
	ctx := context.Background()
	if _, err := Open(ctx, dir); err == nil {
		t.Fatal("second controller accepted")
	}
	if _, err := Initialize(ctx, dir); err == nil {
		t.Fatal("existing state reinitialized")
	}
	s.Close()
	link := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(ctx, link); err == nil {
		t.Fatal("symlink state accepted")
	}
	if err := os.Chmod(filepath.Join(dir, "state.db"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(ctx, dir); err == nil {
		t.Fatal("public database accepted")
	}
}

func TestNativeOnlineBackupAndIsolatedReopen(t *testing.T) {
	s, _ := testStore(t)
	seed(t, s)
	ctx := context.Background()
	before, _ := s.Snapshot(ctx)
	dest := filepath.Join(t.TempDir(), "backup")
	if err := s.Backup(ctx, dest); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateSource(ctx, Source{ID: "after-backup", Kind: "linux"}); err != nil {
		t.Fatal(err)
	}
	restored, err := Open(ctx, dest)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	after, err := restored.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatal("restored online backup differs from committed snapshot")
	}
	if _, err := os.Stat(filepath.Join(dest, "state.db")); err != nil {
		t.Fatal(err)
	}
}

func TestBackupCancellationAndExistingTargets(t *testing.T) {
	s, _ := testStore(t)
	seed(t, s)
	root := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	dest := filepath.Join(root, "cancelled")
	if err := s.Backup(ctx, dest); err == nil {
		t.Fatal("cancelled backup succeeded")
	}
	if _, err := os.Stat(filepath.Join(dest, "state.db")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("cancelled backup published")
	}
	existing := filepath.Join(root, "existing")
	_ = os.Mkdir(existing, 0700)
	marker := filepath.Join(existing, "keep")
	_ = os.WriteFile(marker, []byte("KEEP"), 0600)
	if err := s.Backup(context.Background(), existing); err == nil {
		t.Fatal("existing backup overwritten")
	}
	data, _ := os.ReadFile(marker)
	if string(data) != "KEEP" {
		t.Fatal("existing target changed")
	}
	if err := s.Backup(context.Background(), filepath.Join(root, "missing", "target")); err == nil {
		t.Fatal("missing parent accepted")
	}
	if _, err := s.Snapshot(context.Background()); err != nil {
		t.Fatal("failed backup harmed source", err)
	}
}

func TestNativeDestinationFullDoesNotPublishOrHarmSource(t *testing.T) {
	s, _ := testStore(t)
	seed(t, s)
	before, _ := s.Snapshot(context.Background())
	dest := filepath.Join(t.TempDir(), "too-small")
	// SQLite's native max_page_count raises SQLITE_FULL on the isolated
	// destination. This does not fill any host disk or use real devices.
	if err := s.backup(context.Background(), dest, 1); err == nil {
		t.Fatal("full native backup destination succeeded")
	}
	if _, err := os.Stat(filepath.Join(dest, "state.db")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("failed backup published")
	}
	after, err := s.Snapshot(context.Background())
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("failed native backup changed source")
	}
	if err := s.CreateSource(context.Background(), Source{ID: "still-writable", Kind: "linux"}); err != nil {
		t.Fatal(err)
	}
}

func TestRejectedWritesAndObjectLimitPreserveState(t *testing.T) {
	s, _ := testStore(t)
	seed(t, s)
	ctx := context.Background()
	if _, err := s.db.Exec("PRAGMA query_only=ON"); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateSource(ctx, Source{ID: "rejected", Kind: "linux"}); err == nil {
		t.Fatal("read-only connection wrote state")
	}
	if _, err := s.db.Exec("PRAGMA query_only=OFF"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`WITH RECURSIVE n(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM n WHERE x<4095) INSERT INTO sources SELECT 'extra-'||x,'linux' FROM n`); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateSource(ctx, Source{ID: "overflow", Kind: "linux"}); err == nil {
		t.Fatal("object limit ignored")
	}
	got, err := s.Snapshot(ctx)
	if err != nil || len(got.Sources) != maxObjects {
		t.Fatalf("wrong bounded state: %d %v", len(got.Sources), err)
	}
}

func TestInitialMigrationRollsBackAllChanges(t *testing.T) {
	s, _ := testStore(t)
	// Induce an actual SQLite DDL error after the first CREATE statement.
	for _, table := range []string{"jobs", "policies", "sources"} {
		if _, err := s.db.Exec("DROP TABLE " + table); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.db.Exec("PRAGMA user_version=0"); err != nil {
		t.Fatal(err)
	}
	if err := migrateInitial(context.Background(), s.db); err == nil {
		t.Fatal("conflicting migration succeeded")
	}
	var count, version int
	if err := s.db.QueryRow("SELECT count(*) FROM sqlite_schema WHERE name='sources'").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		t.Fatal(err)
	}
	if count != 0 || version != 0 {
		t.Fatal("partial schema migration committed")
	}
}

func TestConcurrentWritesAndReads(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	var group sync.WaitGroup
	for i := 0; i < 16; i++ {
		group.Add(1)
		go func(i int) {
			defer group.Done()
			if err := s.CreateSource(ctx, Source{ID: fmt.Sprintf("source-%d", i), Kind: "linux"}); err != nil {
				t.Error(err)
			}
			if _, err := s.Snapshot(ctx); err != nil {
				t.Error(err)
			}
		}(i)
	}
	group.Wait()
	snapshot, err := s.Snapshot(ctx)
	if err != nil || len(snapshot.Sources) != 16 {
		t.Fatalf("lost concurrent writes: %d %v", len(snapshot.Sources), err)
	}
}
