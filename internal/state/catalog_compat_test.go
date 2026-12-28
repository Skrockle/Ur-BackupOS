package state

import (
	"context"
	"database/sql"
	"testing"
)

// Test-created legacy databases must have their real historical kind checks.
// Refuse to discard any actual catalog request, job or audit event.
func dropCatalogForLegacy(t *testing.T, db *sql.DB) {
	t.Helper()
	var present int
	if err := db.QueryRow("SELECT count(*) FROM sqlite_schema WHERE name='catalog_requests'").Scan(&present); err != nil {
		t.Fatal(err)
	}
	if present == 0 {
		return
	}
	for _, q := range []string{"SELECT count(*) FROM catalog_requests", "SELECT count(*) FROM job_runs WHERE kind='catalog'", "SELECT count(*) FROM vault_events WHERE action='catalog.requested'"} {
		var count int
		if err := db.QueryRow(q).Scan(&count); err != nil || count != 0 {
			t.Fatal("cannot discard catalog metadata", err)
		}
	}
	ctx := context.Background()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec("DROP TABLE catalog_requests"); err != nil {
		t.Fatal(err)
	}
	// Schema 15 added the durable retention pins; every historical schema
	// predates them. The pin table must be empty before the downgrade.
	var pins int
	if err := tx.QueryRow("SELECT count(*) FROM retention_pins").Scan(&pins); err != nil || pins != 0 {
		t.Fatal("cannot discard real retention pins")
	}
	if _, err := tx.Exec("DROP TABLE retention_pins"); err != nil {
		t.Fatal(err)
	}
	// Schema 16 added the durable prune requests; every historical schema
	// predates them. The request table must be empty before the downgrade.
	var requests int
	if err := tx.QueryRow("SELECT count(*) FROM prune_requests").Scan(&requests); err != nil || requests != 0 {
		t.Fatal("cannot discard real prune requests")
	}
	if _, err := tx.Exec("DROP TABLE prune_requests"); err != nil {
		t.Fatal(err)
	}
	// Schema 20 adds failure causes and restore abandons.
	for _, q := range []string{"DROP TABLE IF EXISTS console_recovery", "DROP TABLE IF EXISTS appliance_setup", "DROP TABLE IF EXISTS console_onetime", "DROP TABLE IF EXISTS identity_denial_groups", "DROP TABLE backup_stats", "DROP TABLE console_accounts", "DROP TABLE job_failures", "DROP TABLE restore_abandons"} {
		if _, err := tx.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	// Schema 19 adds job terminal times; every historical schema predates them.
	if _, err := tx.Exec("DROP TABLE job_times"); err != nil {
		t.Fatal(err)
	}
	// Schema 18 adds the qualified per-policy file selection; every historical
	// schema predates it. The selection must be empty before the downgrade.
	var selection int
	if err := tx.QueryRow("SELECT count(*) FROM policy_selection").Scan(&selection); err != nil || selection != 0 {
		t.Fatal("cannot discard real source selection")
	}
	if _, err := tx.Exec("DROP TABLE policy_selection"); err != nil {
		t.Fatal(err)
	}
	if err := rebuildJobRunsTx(ctx, tx, tablesV12["job_runs"]); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"ALTER TABLE vault_events RENAME TO before_legacy_catalog_events", tablesV12["vault_events"], "INSERT INTO vault_events SELECT * FROM before_legacy_catalog_events", "DROP TABLE before_legacy_catalog_events"} {
		if _, err := tx.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}
func makeSchemaTwelve(t *testing.T, s *Store) {
	t.Helper()
	dropDbForLegacy(t, s.db)
	dropCatalogForLegacy(t, s.db)
	if _, err := s.db.Exec("PRAGMA user_version=12"); err != nil {
		t.Fatal(err)
	}
}
