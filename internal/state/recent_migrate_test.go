package state

import (
	"context"
	"path/filepath"
	"testing"
)

// makeSchemaTwentyFour turns a current test store into one of schema 24.
func makeSchemaTwentyFour(t *testing.T, s *Store) {
	t.Helper()
	for _, q := range []string{"DROP TABLE IF EXISTS console_recovery", "DROP TABLE IF EXISTS appliance_setup", "DROP TABLE IF EXISTS console_onetime", "DROP TABLE identity_denial_groups", "DROP INDEX vault_events_release", "DROP INDEX vault_events_system", "DROP INDEX job_runs_state", "PRAGMA user_version=24"} {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
}

// makeSchemaTwentyThree turns a current test store into one of schema 23.
func makeSchemaTwentyThree(t *testing.T, s *Store) {
	t.Helper()
	for _, q := range []string{"DROP TABLE IF EXISTS console_recovery", "DROP TABLE IF EXISTS appliance_setup", "DROP TABLE IF EXISTS console_onetime", "DROP TABLE IF EXISTS identity_denial_groups", "DROP INDEX IF EXISTS vault_events_release", "DROP INDEX IF EXISTS vault_events_system", "DROP INDEX IF EXISTS job_runs_state", "ALTER TABLE job_failures RENAME TO current_failures", jobFailureTable, "INSERT INTO job_failures SELECT * FROM current_failures", "DROP TABLE current_failures", "PRAGMA user_version=23"} {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
}

// makeSchemaTwentyOne turns a current test store into one of schema 21.
func makeSchemaTwentyOne(t *testing.T, s *Store) {
	t.Helper()
	for _, q := range []string{"DROP TABLE IF EXISTS console_recovery", "DROP TABLE IF EXISTS appliance_setup", "DROP TABLE IF EXISTS console_onetime", "DROP TABLE IF EXISTS identity_denial_groups", "DROP INDEX IF EXISTS vault_events_release", "DROP INDEX IF EXISTS vault_events_system", "DROP INDEX IF EXISTS job_runs_state", "DROP TABLE backup_stats", "ALTER TABLE vault_events RENAME TO current_events", tablesV21["vault_events"], "INSERT INTO vault_events SELECT * FROM current_events", "DROP TABLE current_events", "PRAGMA user_version=21"} {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
}

// makeRecentSchema covers the schemas that only added tables after 18.
func makeRecentSchema(t *testing.T, s *Store, version int) {
	t.Helper()
	if version == 26 {
		for _, q := range []string{"DROP TABLE console_recovery", "PRAGMA user_version=26"} {
			if _, err := s.db.Exec(q); err != nil {
				t.Fatal(err)
			}
		}
		return
	}
	if version == 25 {
		for _, q := range []string{"DROP TABLE console_recovery", "DROP TABLE appliance_setup", "DROP TABLE console_onetime", "PRAGMA user_version=25"} {
			if _, err := s.db.Exec(q); err != nil {
				t.Fatal(err)
			}
		}
		return
	}
	if version == 24 {
		makeSchemaTwentyFour(t, s)
		return
	}
	makeSchemaTwentyThree(t, s)
	if version == 23 {
		return
	}
	if version == 22 {
		for _, q := range []string{"DROP TABLE backup_stats", "PRAGMA user_version=22"} {
			if _, err := s.db.Exec(q); err != nil {
				t.Fatal(err)
			}
		}
		return
	}
	makeSchemaTwentyOne(t, s)
	drops := []string{}
	if version <= 20 {
		drops = append(drops, "DROP TABLE console_accounts", "PRAGMA user_version=20")
	}
	if version <= 19 {
		drops = append(drops, "DROP TABLE job_failures", "DROP TABLE restore_abandons", "PRAGMA user_version=19")
	}
	for _, q := range drops {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
}

// Every released schema must have an explicit upgrade path. Schemas 19 and 20
// had migration steps, but Migrate never opened them (found on the lab VM).
func TestRecentSchemasMigrateToCurrent(t *testing.T) {
	for _, version := range []int{19, 20, 21, 22, 23, 24, 25, 26} {
		ctx := context.Background()
		s, dir := testStore(t)
		seed(t, s)
		makeRecentSchema(t, s, version)
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		if opened, err := Open(ctx, dir); err == nil {
			opened.Close()
			t.Fatalf("schema %d opened without explicit migration", version)
		}
		backup := filepath.Join(filepath.Dir(dir), "before-migration")
		if err := Migrate(ctx, dir, backup); err != nil {
			t.Fatalf("schema %d: %v", version, err)
		}
		current, err := Open(ctx, dir)
		if err != nil {
			t.Fatal(err)
		}
		if err := current.Close(); err != nil {
			t.Fatal(err)
		}
		old, err := openVersion(ctx, backup, false, version)
		if err != nil {
			t.Fatalf("schema %d backup: %v", version, err)
		}
		if err := old.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

// The wider list of causes keeps every recorded cause and stays closed.
func TestQuotaCauseMigrationKeepsRecordedCauses(t *testing.T) {
	ctx := context.Background()
	s, _, claim, _ := agentCompletionFixture(t)
	defer s.Close()
	makeSchemaTwentyThree(t, s)
	insert := "INSERT OR REPLACE INTO job_failures(job_id,execution_id,stage,class,recorded) VALUES(?,?,'execute',?,7)"
	if _, err := s.db.Exec(insert, claim.ID, claim.ExecutionID, "quota"); err == nil {
		t.Fatal("schema 23 took the new cause")
	}
	if _, err := s.db.Exec(insert, claim.ID, claim.ExecutionID, "fenced"); err != nil {
		t.Fatal(err)
	}
	tx, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err = migrateQuotaCauseTx(ctx, tx); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if j := jobByID(t, s, claim.ID); j.FailureStage != "execute" || j.FailureClass != "fenced" {
		t.Fatalf("cause lost: %+v", j)
	}
	if _, err := s.db.Exec(insert, claim.ID, claim.ExecutionID, "full"); err == nil {
		t.Fatal("unknown cause accepted")
	}
}
