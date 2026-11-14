package state

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/testsupport"
)

func makeSchemaEleven(t *testing.T, s *Store) {
	t.Helper()
	dropDbForLegacy(t, s.db)
	dropCatalogForLegacy(t, s.db)
	var count int
	if s.db.QueryRow("SELECT count(*) FROM restore_rejections").Scan(&count) != nil || count != 0 {
		t.Fatal("cannot discard real rejection bindings")
	}
	for _, q := range []string{"DROP TABLE restore_rejections", "PRAGMA user_version=11"} {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRejectionMigrationCrashHelper(t *testing.T) {
	dir := os.Getenv("URBACKUPOS_REJECTION_MIGRATION_CRASH")
	if dir == "" {
		return
	}
	ctx := context.Background()
	s, err := openVersion(ctx, dir, false, 11)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := migrateRestoreRejectionsTx(ctx, tx); err != nil {
		t.Fatal(err)
	}
	if err := validateVersion(ctx, tx, 12); err != nil {
		t.Fatal(err)
	}
	os.Exit(0) // deliberate process loss before SQL commit
}

func TestRejectionSchemaElevenRequiresVerifiedExplicitMigration(t *testing.T) {
	s, dir := testStore(t)
	seed(t, s)
	ctx := context.Background()
	makeSchemaEleven(t, s)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(filepath.Join(dir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	if opened, err := Open(ctx, dir); err == nil {
		opened.Close()
		t.Fatal("Open silently upgraded eleven")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	limit, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(limit, self, "-test.run=^TestRejectionMigrationCrashHelper$")
	cmd.Env = append(os.Environ(), "URBACKUPOS_REJECTION_MIGRATION_CRASH="+dir)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("crash probe: %v %s", err, output)
	}
	after, err := os.ReadFile(filepath.Join(dir, "state.db"))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("uncommitted migration changed original", err)
	}
	if err := Migrate(ctx, dir, dir); err == nil {
		t.Fatal("in-place migration backup accepted")
	}
	backup := filepath.Join(testsupport.TempDir(t), "before-twelve")
	if err := Migrate(ctx, dir, backup); err != nil {
		t.Fatal(err)
	}
	old, err := openVersion(ctx, backup, false, 11)
	if err != nil {
		t.Fatal("verified schema-eleven backup missing", err)
	}
	old.Close()
	current, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer current.Close()
	var count int
	if current.db.QueryRow("SELECT count(*) FROM restore_rejections").Scan(&count) != nil || count != 0 {
		t.Fatal("migration invented rejection evidence")
	}
	if err := current.Close(); err != nil {
		t.Fatal(err)
	}
	if oldReader, err := openVersion(ctx, dir, false, 11); err == nil {
		oldReader.Close()
		t.Fatal("old reader accepted new schema")
	}
}

func TestRejectionLedgerContradictionsPreventReopen(t *testing.T) {
	for _, change := range []string{"UPDATE restore_rejections SET execution_id='bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb'", "UPDATE job_runs SET kind='backup' WHERE job_id='a-rejected'", "UPDATE job_runs SET state='succeeded',backend_ref='point' WHERE job_id='a-rejected'"} {
		t.Run(change, func(t *testing.T) {
			s, dir := testStore(t)
			seed(t, s)
			ctx := context.Background()
			now := time.Now().UTC()
			if err := s.Enqueue(ctx, Job{ID: "a-rejected", PolicyID: "daily", Kind: "restore"}); err != nil {
				t.Fatal(err)
			}
			c := mustClaim(t, s, now)
			if err := s.Resolve(ctx, c, now, Outcome{JobID: c.ID, ExecutionID: c.ExecutionID, Status: RejectedBeforeStart, Quiescent: true, NotStarted: true, RejectionDigest: strings.Repeat("a", 64)}); err != nil {
				t.Fatal(err)
			}
			if _, err := s.db.Exec(change); err != nil {
				t.Fatal(err)
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			if reopened, err := Open(ctx, dir); err == nil {
				reopened.Close()
				t.Fatal("contradictory rejection ledger opened")
			}
		})
	}
}
