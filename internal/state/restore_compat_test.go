package state

import (
	"database/sql"
	"testing"
)

// Legacy fixtures must have the actual historical schema, not a new database
// with only user_version changed. Never discard real restore data for a fixture.
// dropDbForLegacy removes the database backup record table — the newest
// schema addition — so every legacy reconstruction starts from a clean
// historical layout, with the same population guard as the other helpers.
func dropDbForLegacy(t *testing.T, db *sql.DB) {
	t.Helper()
	var dbPresent int
	if db.QueryRow("SELECT count(*) FROM sqlite_schema WHERE name='db_backups'").Scan(&dbPresent) != nil {
		t.Fatal("read database backup schema")
	}
	if dbPresent == 0 {
		return
	}
	var dbRows int
	if db.QueryRow("SELECT count(*) FROM db_backups").Scan(&dbRows) != nil || dbRows != 0 {
		t.Fatal("cannot represent populated database backups in historical schema")
	}
	if _, err := db.Exec("DROP TABLE db_backups"); err != nil {
		t.Fatal(err)
	}
}

func dropRestoreForLegacy(t *testing.T, db *sql.DB) {
	t.Helper()
	dropDbForLegacy(t, db)
	dropCatalogForLegacy(t, db)
	var ledger int
	if db.QueryRow("SELECT count(*) FROM sqlite_schema WHERE name='restore_rejections'").Scan(&ledger) != nil {
		t.Fatal("read rejection schema")
	}
	if ledger != 0 {
		var count int
		if db.QueryRow("SELECT count(*) FROM restore_rejections").Scan(&count) != nil || count != 0 {
			t.Fatal("cannot discard real rejection evidence")
		}
		if _, err := db.Exec("DROP TABLE restore_rejections"); err != nil {
			t.Fatal(err)
		}
	}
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
