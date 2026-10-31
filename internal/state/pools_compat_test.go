package state

import (
	"database/sql"
	"testing"
)

func dropPoolTables(t *testing.T, s *Store) { t.Helper(); dropPoolTablesDB(t, s.db) }
func dropPoolTablesDB(t *testing.T, db *sql.DB) {
	t.Helper()
	dropRestoreForLegacy(t, db)
	for _, name := range []string{"execution_admissions", "agent_dispatches", "pool_jobs", "pool_runs", "pool_members", "job_pools"} {
		if _, err := db.Exec("DROP TABLE IF EXISTS " + name); err != nil {
			t.Fatal(err)
		}
	}
}

func makeSchemaSeven(t *testing.T, s *Store) {
	t.Helper()
	dropPoolTables(t, s)
	for _, q := range []string{"ALTER TABLE vault_events RENAME TO current_pool_events", tablesV7["vault_events"], "INSERT INTO vault_events SELECT * FROM current_pool_events", "DROP TABLE current_pool_events", "PRAGMA user_version=7"} {
		if _, e := s.db.Exec(q); e != nil {
			t.Fatal(e)
		}
	}
}
