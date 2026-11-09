package state

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
	"ur-backupos/internal/testsupport"
)

func catalogMigrationFixture(t *testing.T) (string, map[string][32]byte, Claim) {
	t.Helper()
	s, dir, r, b := restoreRequestFixture(t)
	ctx := context.Background()
	now := time.Now().UTC()
	r.ID = "a-rejected"
	if err := s.CreateRestoreRequest(ctx, LocalVaultCaller(), r, b); err != nil {
		t.Fatal(err)
	}
	rejected := mustClaim(t, s, now)
	if rejected.ID != r.ID {
		t.Fatal("rejection claim")
	}
	if err := s.Resolve(ctx, rejected, now, Outcome{JobID: rejected.ID, ExecutionID: rejected.ExecutionID, Status: RejectedBeforeStart, Quiescent: true, NotStarted: true, RejectionDigest: strings.Repeat("b", 64)}); err != nil {
		t.Fatal(err)
	}
	if err := s.createJobPoolAt(ctx, LocalVaultCaller(), testPool(), now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := s.Enqueue(ctx, Job{ID: "z-pool-backup", PolicyID: r.PolicyID}); err != nil {
		t.Fatal(err)
	}
	r.ID = "active-restore"
	if err := s.CreateRestoreRequest(ctx, LocalVaultCaller(), r, b); err != nil {
		t.Fatal(err)
	}
	active, err := s.ClaimNextObservedScoped(ctx, now, 8, time.Minute, poolSample(now), ClaimScope{PolicyIDs: []string{r.PolicyID}, Kinds: []string{"restore"}})
	if err != nil || active.ID != r.ID {
		t.Fatal("active restore fixture", err)
	}
	makeSchemaTwelve(t, s)
	hashes := catalogMigrationHashes(t, s.db)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	return dir, hashes, active
}
func catalogMigrationHashes(t *testing.T, db schemaReader) map[string][32]byte {
	t.Helper()
	result := map[string][32]byte{}
	for _, name := range append(append([]string{"job_runs", "vault_events"}, jobRunChildren...), "pool_runs", "pool_members") {
		rows, err := db.QueryContext(context.Background(), "SELECT * FROM "+name+" ORDER BY 1")
		if err != nil {
			t.Fatal(err)
		}
		columns, err := rows.Columns()
		if err != nil {
			rows.Close()
			t.Fatal(err)
		}
		var items [][]any
		for rows.Next() {
			values := make([]any, len(columns))
			pointers := make([]any, len(columns))
			for i := range pointers {
				pointers[i] = &values[i]
			}
			if err := rows.Scan(pointers...); err != nil {
				rows.Close()
				t.Fatal(err)
			}
			for i, v := range values {
				if raw, ok := v.([]byte); ok {
					values[i] = append([]byte(nil), raw...)
				}
			}
			items = append(items, values)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(items)
		if err != nil {
			t.Fatal(err)
		}
		result[name] = sha256.Sum256(raw)
	}
	return result
}
func TestCatalogMigrationCrashHelper(t *testing.T) {
	dir := os.Getenv("URBACKUPOS_CATALOG_MIGRATION_CRASH")
	if dir == "" {
		return
	}
	ctx := context.Background()
	s, err := openVersion(ctx, dir, false, 12)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("URBACKUPOS_CATALOG_CRASH_PHASE") == "parent-dropped" {
		for _, name := range append([]string{"job_runs"}, jobRunChildren...) {
			if _, err := tx.ExecContext(ctx, "CREATE TEMP TABLE catalog_before_"+name+" AS SELECT * FROM "+name); err != nil {
				t.Fatal(err)
			}
		}
		for _, name := range jobRunChildren {
			if _, err := tx.ExecContext(ctx, "DROP TABLE "+name); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := tx.ExecContext(ctx, "DROP TABLE job_runs"); err != nil {
			t.Fatal(err)
		}
	} else {
		if err := migrateCatalogRequestsTx(ctx, tx); err != nil {
			t.Fatal(err)
		}
		if err := validateVersion(ctx, tx, 13); err != nil {
			t.Fatal(err)
		}
	}
	os.Exit(0) // deliberate process loss while SQLite owns an uncommitted graph
}
func TestCatalogSchemaTwelveMigrationPreservesGraphAndCrashRollback(t *testing.T) {
	dir, hashes, active := catalogMigrationFixture(t)
	ctx := context.Background()
	before, err := os.ReadFile(filepath.Join(dir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	if opened, err := Open(ctx, dir); err == nil {
		opened.Close()
		t.Fatal("Open silently migrated twelve")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, phase := range []string{"parent-dropped", "before-commit"} {
		limited, cancel := context.WithTimeout(ctx, 15*time.Second)
		cmd := exec.CommandContext(limited, self, "-test.run=^TestCatalogMigrationCrashHelper$")
		cmd.Env = append(os.Environ(), "URBACKUPOS_CATALOG_MIGRATION_CRASH="+dir, "URBACKUPOS_CATALOG_CRASH_PHASE="+phase)
		output, err := cmd.CombinedOutput()
		cancel()
		if err != nil {
			t.Fatalf("migration crash %s: %v %s", phase, err, output)
		}
		after, err := os.ReadFile(filepath.Join(dir, "state.db"))
		if err != nil || !bytes.Equal(before, after) {
			t.Fatal("uncommitted graph replacement changed original", phase, err)
		}
	}
	backup := filepath.Join(testsupport.TempDir(t), "before-thirteen")
	if err := Migrate(ctx, dir, backup); err != nil {
		t.Fatal(err)
	}
	old, err := openVersion(ctx, backup, false, 12)
	if err != nil {
		t.Fatal("verified schema-twelve backup", err)
	}
	if !reflect.DeepEqual(hashes, catalogMigrationHashes(t, old.db)) {
		old.Close()
		t.Fatal("before-copy graph changed")
	}
	old.Close()
	inspected, err := openVersionMode(ctx, dir, false, schemaVersion, true)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(hashes, catalogMigrationHashes(t, inspected.db)) {
		inspected.Close()
		t.Fatal("migration changed prior rows/locks/admissions")
	}
	var temp int
	if inspected.db.QueryRow("SELECT count(*) FROM sqlite_temp_schema WHERE name LIKE 'catalog_before_%'").Scan(&temp) != nil || temp != 0 {
		t.Fatal("temporary migration state leaked")
	}
	inspected.Close()
	current, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer current.Close()
	inventory, err := current.Inventory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, job := range inventory {
		if job.ID == active.ID {
			found = true
			if job.State != "reconciling" || job.ExecutionID != active.ExecutionID || job.Attempt != active.Attempt || job.Token != "" {
				t.Fatal("old execution not fenced")
			}
		}
	}
	if !found {
		t.Fatal("active restore lost")
	}
	var count int
	if current.db.QueryRow("SELECT count(*) FROM catalog_requests").Scan(&count) != nil || count != 0 {
		t.Fatal("migration invented catalog intent")
	}
	current.Close()
	if oldReader, err := openVersion(ctx, dir, false, 12); err == nil {
		oldReader.Close()
		t.Fatal("old reader accepted thirteen")
	}
}
