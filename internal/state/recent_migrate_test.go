package state

import (
	"context"
	"path/filepath"
	"testing"
)

// Every released schema must have an explicit upgrade path. Schemas 19 and 20
// had migration steps, but Migrate never opened them (found on the lab VM).
func TestSchemaNineteenAndTwentyMigrateToCurrent(t *testing.T) {
	for _, version := range []int{19, 20} {
		ctx := context.Background()
		s, dir := testStore(t)
		seed(t, s)
		drops := []string{"DROP TABLE console_accounts", "PRAGMA user_version=20"}
		if version == 19 {
			drops = append(drops, "DROP TABLE job_failures", "DROP TABLE restore_abandons", "PRAGMA user_version=19")
		}
		for _, q := range drops {
			if _, err := s.db.Exec(q); err != nil {
				t.Fatal(err)
			}
		}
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
