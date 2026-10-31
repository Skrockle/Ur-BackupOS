package state

import (
	"database/sql"
	"testing"
)

// Legacy fixtures must have the actual historical schema, not a new database
// with only user_version changed. Never discard real restore data for a fixture.
func dropRestoreForLegacy(t *testing.T, db *sql.DB) {
	t.Helper()
	var present int
	if db.QueryRow("SELECT count(*) FROM sqlite_schema WHERE name='restore_requests'").Scan(&present) != nil {
		t.Fatal("read restore schema")
	}
	if present == 0 {
		return
	}
	var rows, events int
	if db.QueryRow("SELECT count(*) FROM restore_requests").Scan(&rows) != nil || db.QueryRow("SELECT count(*) FROM vault_events WHERE action='restore.requested'").Scan(&events) != nil || rows != 0 || events != 0 {
		t.Fatal("cannot represent populated restores in historical schema")
	}
	for _, query := range []string{"DROP TABLE restore_requests", "ALTER TABLE vault_events RENAME TO before_legacy_restore_events", tablesV10["vault_events"], "INSERT INTO vault_events SELECT * FROM before_legacy_restore_events", "DROP TABLE before_legacy_restore_events"} {
		if _, err := db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
}
