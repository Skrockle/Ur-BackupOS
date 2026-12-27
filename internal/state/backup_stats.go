package state

import (
	"context"
	"database/sql"
)

// BackupStats is what the backup engine measured for one backup. It is shown
// to people only and never decides about success, permission or retention.
type BackupStats struct {
	StartedAt  int64 `json:"started_at"` // UTC unix seconds
	EndedAt    int64 `json:"ended_at"`   // UTC unix seconds
	TotalBytes int64 `json:"total_bytes"`
	// AddedBytes is what the backup newly stored, after compression.
	AddedBytes int64 `json:"added_bytes"`
	Files      int64 `json:"files"`
}

const (
	minStatsTime = 946684800  // 2000-01-01, as validTime
	maxStatsTime = 7258118400 // 2200-01-01
)

// Known tells whether the values are measured. The zero value is unknown, as
// is every implausible one.
func (b BackupStats) Known() bool {
	return b.StartedAt >= minStatsTime && b.EndedAt >= b.StartedAt && b.EndedAt < maxStatsTime && b.TotalBytes >= 0 && b.AddedBytes >= 0 && b.Files >= 0
}

// backupStatsTable keeps the measured values of a confirmed backup. Jobs that
// ended before schema 23 and backups without plausible values have no row.
var backupStatsTable = `CREATE TABLE backup_stats (
 job_id TEXT PRIMARY KEY NOT NULL REFERENCES job_runs(job_id) ON DELETE RESTRICT,
 started INTEGER NOT NULL CHECK(started>=946684800),
 ended INTEGER NOT NULL CHECK(ended>=started AND ended<7258118400),
 total_bytes INTEGER NOT NULL CHECK(total_bytes>=0),
 added_bytes INTEGER NOT NULL CHECK(added_bytes>=0),
 files INTEGER NOT NULL CHECK(files>=0)
) STRICT`

var tablesV23 = func() map[string]string {
	r := map[string]string{}
	for k, v := range tablesV22 {
		r[k] = v
	}
	r["backup_stats"] = backupStatsTable
	return r
}()

// migrateBackupStatsTx adds the table. Existing backups keep no values: the
// migration never invents any.
func migrateBackupStatsTx(ctx context.Context, tx *sql.Tx) error {
	for _, q := range []string{backupStatsTable, "PRAGMA user_version=23"} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	return nil
}

// recordBackupStats stores the values of a succeeded backup within its
// resolving transaction. Missing or implausible values leave no row and never
// change the outcome.
func (s *Store) recordBackupStats(ctx context.Context, tx *sql.Tx, c Claim, stats *BackupStats) error {
	if s.schema < 23 || c.Kind != "backup" || stats == nil || !stats.Known() {
		return nil
	}
	_, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO backup_stats(job_id,started,ended,total_bytes,added_bytes,files) VALUES(?,?,?,?,?,?)", c.ID, stats.StartedAt, stats.EndedAt, stats.TotalBytes, stats.AddedBytes, stats.Files)
	return err
}
