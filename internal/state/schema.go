package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// SchemaVersion is the canonical current state version for native CLI results.
const SchemaVersion = 27
const schemaVersion = SchemaVersion
const applicationID = 0x55524231
const maxObjects = 4096

// No secrets or executable configuration belongs in this initial metadata schema.
var tablesV1 = map[string]string{
	"sources":  `CREATE TABLE sources (id TEXT PRIMARY KEY NOT NULL CHECK(length(id) BETWEEN 1 AND 64 AND id GLOB '[a-z0-9]*' AND id NOT GLOB '*[^a-z0-9_-]*'), kind TEXT NOT NULL CHECK(kind IN ('linux','windows','qnap','unraid','macos'))) STRICT`,
	"targets":  `CREATE TABLE targets (id TEXT PRIMARY KEY NOT NULL CHECK(length(id) BETWEEN 1 AND 64 AND id GLOB '[a-z0-9]*' AND id NOT GLOB '*[^a-z0-9_-]*'), kind TEXT NOT NULL CHECK(kind IN ('local','usb','s3'))) STRICT`,
	"policies": `CREATE TABLE policies (id TEXT PRIMARY KEY NOT NULL CHECK(length(id) BETWEEN 1 AND 64 AND id GLOB '[a-z0-9]*' AND id NOT GLOB '*[^a-z0-9_-]*'), source_id TEXT NOT NULL REFERENCES sources(id) ON DELETE RESTRICT, target_id TEXT NOT NULL REFERENCES targets(id) ON DELETE RESTRICT) STRICT`,
	"jobs":     `CREATE TABLE jobs (id TEXT PRIMARY KEY NOT NULL CHECK(length(id) BETWEEN 1 AND 64 AND id GLOB '[a-z0-9]*' AND id NOT GLOB '*[^a-z0-9_-]*'), policy_id TEXT NOT NULL REFERENCES policies(id) ON DELETE RESTRICT, state TEXT NOT NULL CHECK(state = 'queued')) STRICT`,
}

var tablesV2 = func() map[string]string {
	result := map[string]string{}
	for name, sql := range tablesV1 {
		result[name] = sql
	}
	result["job_runs"] = `CREATE TABLE job_runs (job_id TEXT PRIMARY KEY NOT NULL REFERENCES jobs(id) ON DELETE RESTRICT, kind TEXT NOT NULL CHECK(kind IN ('backup','archive','restore','prune')), archive_target_id TEXT REFERENCES targets(id) ON DELETE RESTRICT, state TEXT NOT NULL CHECK(state IN ('queued','running','reconciling','succeeded','failed')), attempt INTEGER NOT NULL DEFAULT 0 CHECK(attempt BETWEEN 0 AND 3), execution_id TEXT NOT NULL DEFAULT '', claim_token TEXT NOT NULL DEFAULT '', owner_epoch TEXT NOT NULL DEFAULT '', lease_until INTEGER NOT NULL DEFAULT 0 CHECK(lease_until >= 0), next_run INTEGER NOT NULL DEFAULT 0 CHECK(next_run >= 0), backend_ref TEXT NOT NULL DEFAULT '' CHECK(length(backend_ref) <= 64), CHECK((kind = 'archive' AND archive_target_id IS NOT NULL) OR (kind != 'archive' AND archive_target_id IS NULL))) STRICT`
	result["job_locks"] = `CREATE TABLE job_locks (resource TEXT PRIMARY KEY NOT NULL CHECK(length(resource) BETWEEN 1 AND 72), job_id TEXT NOT NULL REFERENCES job_runs(job_id) ON DELETE RESTRICT, execution_id TEXT NOT NULL CHECK(length(execution_id) = 32)) STRICT`
	result["schedules"] = `CREATE TABLE schedules (id TEXT PRIMARY KEY NOT NULL CHECK(length(id) BETWEEN 1 AND 64 AND id GLOB '[a-z0-9]*' AND id NOT GLOB '*[^a-z0-9_-]*'), policy_id TEXT NOT NULL REFERENCES policies(id) ON DELETE RESTRICT, zone TEXT NOT NULL CHECK(length(zone) BETWEEN 1 AND 128), hour INTEGER NOT NULL CHECK(hour BETWEEN 0 AND 23), minute INTEGER NOT NULL CHECK(minute BETWEEN 0 AND 59), last_date TEXT NOT NULL DEFAULT '' CHECK(length(last_date) IN (0,10))) STRICT`
	return result
}()

var identityTables = []string{"identities", "identity_sources", "identity_repositories", "identity_credentials", "identity_invitations", "identity_events", "identity_denials"}
var tablesV3 = func() map[string]string {
	result := map[string]string{}
	for k, v := range tablesV2 {
		result[k] = v
	}
	result["identities"] = `CREATE TABLE identities (id TEXT PRIMARY KEY NOT NULL CHECK(length(id) BETWEEN 1 AND 64 AND id GLOB '[a-z0-9]*' AND id NOT GLOB '*[^a-z0-9_-]*'), role TEXT NOT NULL CHECK(role IN ('administrator','backupoperator','auditor','agent')), state TEXT NOT NULL CHECK(state IN ('pending','active','revoked')), revoked_at INTEGER NOT NULL DEFAULT 0 CHECK(revoked_at >= 0), revoked_by TEXT NOT NULL DEFAULT '') STRICT`
	result["identity_sources"] = `CREATE TABLE identity_sources (identity_id TEXT NOT NULL REFERENCES identities(id) ON DELETE RESTRICT, source_id TEXT NOT NULL REFERENCES sources(id) ON DELETE RESTRICT, PRIMARY KEY(identity_id,source_id)) STRICT`
	result["identity_repositories"] = `CREATE TABLE identity_repositories (identity_id TEXT NOT NULL REFERENCES identities(id) ON DELETE RESTRICT, repository_id TEXT NOT NULL REFERENCES targets(id) ON DELETE RESTRICT, PRIMARY KEY(identity_id,repository_id)) STRICT`
	result["identity_credentials"] = `CREATE TABLE identity_credentials (fingerprint TEXT PRIMARY KEY NOT NULL CHECK(length(fingerprint)=64 AND fingerprint NOT GLOB '*[^a-f0-9]*'), identity_id TEXT NOT NULL REFERENCES identities(id) ON DELETE RESTRICT, not_before INTEGER NOT NULL, not_after INTEGER NOT NULL CHECK(not_after > not_before), revoked_at INTEGER NOT NULL DEFAULT 0 CHECK(revoked_at >= 0)) STRICT`
	result["identity_invitations"] = `CREATE TABLE identity_invitations (token_hash TEXT PRIMARY KEY NOT NULL CHECK(length(token_hash)=64 AND token_hash NOT GLOB '*[^a-f0-9]*'), identity_id TEXT NOT NULL REFERENCES identities(id) ON DELETE RESTRICT, fingerprint TEXT NOT NULL CHECK(length(fingerprint)=64 AND fingerprint NOT GLOB '*[^a-f0-9]*'), not_before INTEGER NOT NULL, not_after INTEGER NOT NULL CHECK(not_after > not_before), issued INTEGER NOT NULL CHECK(issued > 0), expires INTEGER NOT NULL CHECK(expires > issued), consumed INTEGER NOT NULL DEFAULT 0 CHECK(consumed IN (0,1)), old_fingerprint TEXT REFERENCES identity_credentials(fingerprint) ON DELETE RESTRICT) STRICT`
	result["identity_events"] = `CREATE TABLE identity_events (seq INTEGER PRIMARY KEY NOT NULL, occurred INTEGER NOT NULL CHECK(occurred > 0), actor TEXT NOT NULL CHECK(length(actor) BETWEEN 1 AND 64), subject TEXT NOT NULL REFERENCES identities(id) ON DELETE RESTRICT, action TEXT NOT NULL CHECK(action IN ('identity.invited','identity.enrolled','credential.rotation-prepared','credential.rotated','identity.revoked'))) STRICT`
	result["identity_denials"] = `CREATE TABLE identity_denials (id INTEGER PRIMARY KEY NOT NULL CHECK(id=1), count INTEGER NOT NULL CHECK(count BETWEEN 0 AND 9223372036854775806), last_at INTEGER NOT NULL CHECK(last_at >= 0)) STRICT`
	return result
}()

var tablesV4 = func() map[string]string {
	result := map[string]string{}
	for k, v := range tablesV3 {
		result[k] = v
	}
	for k, v := range vaultSchema {
		result[k] = v
	}
	return result
}()

var tablesV5 = func() map[string]string {
	r := map[string]string{}
	for k, v := range tablesV4 {
		r[k] = v
	}
	for k, v := range auditSchema {
		r[k] = v
	}
	return r
}()

var tablesV6 = func() map[string]string {
	r := map[string]string{}
	for k, v := range tablesV5 {
		r[k] = v
	}
	r["vault_events"] = strings.Replace(tablesV5["vault_events"], "'recovery.staged'", "'recovery.staged','browser.login','browser.logout','pki.ca-prepared','pki.ca-completed','pki.issue-prepared','pki.issue-completed'", 1)
	return r
}()

var tablesV7 = func() map[string]string {
	r := map[string]string{}
	for k, v := range tablesV6 {
		r[k] = v
	}
	r["vault_events"] = strings.Replace(tablesV6["vault_events"], "'browser.login'", "'browser.login','configuration.source-created','configuration.target-created','configuration.plan-created'", 1)
	return r
}()

var poolTables = []string{"job_pools", "pool_members", "pool_runs", "pool_jobs"}
var poolSchema = map[string]string{
	"job_pools":    `CREATE TABLE job_pools (id TEXT PRIMARY KEY NOT NULL CHECK(length(id) BETWEEN 1 AND 64 AND id GLOB '[a-z0-9]*' AND id NOT GLOB '*[^a-z0-9_-]*'), zone TEXT NOT NULL CHECK(length(zone) BETWEEN 1 AND 128), hour INTEGER NOT NULL CHECK(hour BETWEEN 0 AND 23), minute INTEGER NOT NULL CHECK(minute BETWEEN 0 AND 59), window_minutes INTEGER NOT NULL CHECK(window_minutes BETWEEN 1 AND 720), max_parallel INTEGER NOT NULL CHECK(max_parallel BETWEEN 1 AND 8), cpu_limit INTEGER NOT NULL CHECK(cpu_limit BETWEEN 1 AND 95), memory_limit INTEGER NOT NULL CHECK(memory_limit BETWEEN 1 AND 95), io_limit INTEGER NOT NULL CHECK(io_limit BETWEEN 1 AND 50), network_mbps INTEGER NOT NULL CHECK(network_mbps BETWEEN 1 AND 1000000), start_gap INTEGER NOT NULL CHECK(start_gap BETWEEN 5 AND 300), last_date TEXT NOT NULL DEFAULT '' CHECK(length(last_date) IN (0,10)), last_start INTEGER NOT NULL DEFAULT 0 CHECK(last_start>=0)) STRICT`,
	"pool_members": `CREATE TABLE pool_members (policy_id TEXT PRIMARY KEY NOT NULL REFERENCES policies(id) ON DELETE RESTRICT, pool_id TEXT NOT NULL REFERENCES job_pools(id) ON DELETE RESTRICT) STRICT`,
	"pool_runs":    `CREATE TABLE pool_runs (pool_id TEXT NOT NULL REFERENCES job_pools(id) ON DELETE RESTRICT, day TEXT NOT NULL CHECK(length(day)=10), opens INTEGER NOT NULL CHECK(opens>0), closes INTEGER NOT NULL CHECK(closes>opens), PRIMARY KEY(pool_id,day)) STRICT`,
	"pool_jobs":    `CREATE TABLE pool_jobs (job_id TEXT PRIMARY KEY NOT NULL REFERENCES job_runs(job_id) ON DELETE RESTRICT, pool_id TEXT NOT NULL, day TEXT NOT NULL, FOREIGN KEY(pool_id,day) REFERENCES pool_runs(pool_id,day) ON DELETE RESTRICT) STRICT`,
}
var tablesV8 = func() map[string]string {
	r := map[string]string{}
	for k, v := range tablesV7 {
		r[k] = v
	}
	for k, v := range poolSchema {
		r[k] = v
	}
	r["vault_events"] = strings.Replace(tablesV7["vault_events"], "'configuration.plan-created'", "'configuration.plan-created','configuration.pool-created'", 1)
	return r
}()

func migratePoolsTx(ctx context.Context, tx *sql.Tx) error {
	for _, name := range poolTables {
		if _, err := tx.ExecContext(ctx, tablesV8[name]); err != nil {
			return err
		}
	}
	for _, q := range []string{"ALTER TABLE vault_events RENAME TO before_pool_events", tablesV8["vault_events"], "INSERT INTO vault_events SELECT * FROM before_pool_events", "DROP TABLE before_pool_events", "PRAGMA user_version=8"} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	return nil
}

func migrateConfigurationTx(ctx context.Context, tx *sql.Tx) error {
	for _, q := range []string{"ALTER TABLE vault_events RENAME TO configuration_previous_events", tablesV7["vault_events"], "INSERT INTO vault_events SELECT * FROM configuration_previous_events", "DROP TABLE configuration_previous_events", "PRAGMA user_version=7"} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	return nil
}

func migrateSecurityTx(ctx context.Context, tx *sql.Tx) error {
	for _, q := range []string{"ALTER TABLE vault_events RENAME TO previous_vault_events", tablesV6["vault_events"], "INSERT INTO vault_events SELECT * FROM previous_vault_events", "DROP TABLE previous_vault_events", "PRAGMA user_version=6"} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	return nil
}

var tablesV9 = func() map[string]string {
	r := map[string]string{}
	for k, v := range tablesV8 {
		r[k] = v
	}
	r["agent_dispatches"] = dispatchTable
	return r
}()

var tablesV10 = func() map[string]string {
	r := map[string]string{}
	for k, v := range tablesV9 {
		r[k] = v
	}
	r["execution_admissions"] = admissionTable
	return r
}()

var tablesV11 = func() map[string]string {
	r := map[string]string{}
	for k, v := range tablesV10 {
		r[k] = v
	}
	r["restore_requests"] = restoreRequestTable
	r["vault_events"] = strings.Replace(tablesV10["vault_events"], "'configuration.pool-created'", "'configuration.pool-created','restore.requested'", 1)
	return r
}()

var tablesV12 = func() map[string]string {
	r := map[string]string{}
	for k, v := range tablesV11 {
		r[k] = v
	}
	r["restore_rejections"] = restoreRejectionTable
	return r
}()
var tablesV13 = func() map[string]string {
	r := map[string]string{}
	for k, v := range tablesV12 {
		r[k] = v
	}
	r["job_runs"] = strings.Replace(tablesV12["job_runs"], "'restore','prune'", "'restore','prune','catalog'", 1)
	r["catalog_requests"] = catalogRequestTable
	r["vault_events"] = strings.Replace(tablesV12["vault_events"], "'restore.requested'", "'restore.requested','catalog.requested'", 1)
	return r
}()
var tablesV14 = func() map[string]string {
	r := map[string]string{}
	for k, v := range tablesV13 {
		r[k] = v
	}
	r["vault_events"] = strings.Replace(tablesV13["vault_events"], "'catalog.requested'", "'catalog.requested','identity.denied'", 1)
	return r
}()
var retentionPinTable = `CREATE TABLE retention_pins (id TEXT PRIMARY KEY NOT NULL CHECK(length(id)=32), repository_id TEXT NOT NULL REFERENCES targets(id) ON DELETE RESTRICT, snapshot_id TEXT NOT NULL CHECK(length(snapshot_id)=64), reason TEXT NOT NULL CHECK(length(reason)<=256), created INTEGER NOT NULL CHECK(created>0), created_by TEXT NOT NULL CHECK(length(created_by) BETWEEN 1 AND 64)) STRICT`

var tablesV15 = func() map[string]string {
	r := map[string]string{}
	for k, v := range tablesV14 {
		r[k] = v
	}
	r["retention_pins"] = retentionPinTable
	r["vault_events"] = strings.Replace(tablesV14["vault_events"], "'identity.denied'", "'identity.denied','retention.pinned','retention.unpinned'", 1)
	return r
}()

// sourceSelectionTable is the qualified per-policy file selection: bounded
// include/exclude pattern lists and the consistency profile the execution
// must apply. The mode is fail-closed at the schema level (only the
// qualified live-file mode is expressible); the record is configuration,
// never an execution permission.
var sourceSelectionTable = `CREATE TABLE policy_selection (
 policy_id TEXT PRIMARY KEY NOT NULL REFERENCES policies(id) ON DELETE RESTRICT,
 mode TEXT NOT NULL CHECK(mode IN ('live-files')),
 include TEXT NOT NULL DEFAULT '' CHECK(length(include)<=4096),
 exclude TEXT NOT NULL DEFAULT '' CHECK(length(exclude)<=4096),
 created INTEGER NOT NULL CHECK(created>0)
) STRICT`

var tablesV18 = func() map[string]string {
	r := map[string]string{}
	for k, v := range tablesV17 {
		r[k] = v
	}
	r["policy_selection"] = sourceSelectionTable
	return r
}()

// jobTimesTable records when a job reached a terminal state (succeeded or
// failed), as UTC unix seconds. It is display evidence only, never an
// execution permission; jobs finished before schema 19 simply have no row.
var jobTimesTable = `CREATE TABLE job_times (
 job_id TEXT PRIMARY KEY NOT NULL REFERENCES job_runs(job_id) ON DELETE RESTRICT,
 finished INTEGER NOT NULL CHECK(finished>0)
) STRICT`

var tablesV19 = func() map[string]string {
	r := map[string]string{}
	for k, v := range tablesV18 {
		r[k] = v
	}
	r["job_times"] = jobTimesTable
	return r
}()

// jobFailureTable keeps the bounded cause of the latest failed or uncertain
// step of an execution: a fixed stage and error class, never free text or a
// path. It is display evidence only, never an execution permission.
var jobFailureTable = `CREATE TABLE job_failures (
 job_id TEXT PRIMARY KEY NOT NULL REFERENCES job_runs(job_id) ON DELETE RESTRICT,
 execution_id TEXT NOT NULL CHECK(length(execution_id)=32 AND execution_id NOT GLOB '*[^0-9a-f]*'),
 stage TEXT NOT NULL CHECK(stage IN ('execute','inspect','destination','process','root-check','verification','evidence')),
 class TEXT NOT NULL CHECK(class IN ('uncertain','unavailable','identity','fenced','canceled','other')),
 recorded INTEGER NOT NULL CHECK(recorded>0)
) STRICT`

// restoreAbandonTable records the operator decision that closed a hanging
// restore execution. The row is the audit evidence of restore-abandon.
var restoreAbandonTable = `CREATE TABLE restore_abandons (
 job_id TEXT PRIMARY KEY NOT NULL REFERENCES job_runs(job_id) ON DELETE RESTRICT,
 execution_id TEXT NOT NULL CHECK(length(execution_id)=32 AND execution_id NOT GLOB '*[^0-9a-f]*'),
 reason TEXT NOT NULL CHECK(length(reason) BETWEEN 1 AND 200),
 recorded INTEGER NOT NULL CHECK(recorded>0)
) STRICT`

var tablesV20 = func() map[string]string {
	r := map[string]string{}
	for k, v := range tablesV19 {
		r[k] = v
	}
	r["job_failures"] = jobFailureTable
	r["restore_abandons"] = restoreAbandonTable
	return r
}()
var tablesV21 = func() map[string]string {
	r := map[string]string{}
	for k, v := range tablesV20 {
		r[k] = v
	}
	r["console_accounts"] = consoleAccountTable
	return r
}()

var tablesV22 = func() map[string]string {
	r := map[string]string{}
	for k, v := range tablesV21 {
		r[k] = v
	}
	r["vault_events"] = strings.Replace(tablesV21["vault_events"], "'retention.requested'", "'retention.requested','system.requested','system.completed'", 1)
	return r
}()

// tablesV24 adds the cause "quota": the storage limit of a computer is reached.
var tablesV24 = func() map[string]string {
	r := map[string]string{}
	for k, v := range tablesV23 {
		r[k] = v
	}
	r["job_failures"] = strings.Replace(jobFailureTable, "'canceled','other'", "'canceled','other','quota'", 1)
	return r
}()
var tables = tablesV27

// migrateQuotaCauseTx rebuilds the closed list of causes. Existing causes stay
// as they are; none is reinterpreted.
func migrateQuotaCauseTx(ctx context.Context, tx *sql.Tx) error {
	for _, q := range []string{"ALTER TABLE job_failures RENAME TO before_quota_cause", tablesV24["job_failures"], "INSERT INTO job_failures SELECT * FROM before_quota_cause", "DROP TABLE before_quota_cause", "PRAGMA user_version=24"} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	return nil
}

// migrateSystemEventsTx adds the two actions for changes to the system itself
// (network, power and others). What changed is the subject, so a further
// system function needs no new schema. Existing events stay as they are.
func migrateSystemEventsTx(ctx context.Context, tx *sql.Tx) error {
	for _, q := range []string{"ALTER TABLE vault_events RENAME TO before_system_events", tablesV22["vault_events"], "INSERT INTO vault_events SELECT * FROM before_system_events", "DROP TABLE before_system_events", "PRAGMA user_version=22"} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	return nil
}

// migrateConsoleAccountsTx adds console accounts (#105). No account exists
// after the migration; the first one is created with the local CLI.
func migrateConsoleAccountsTx(ctx context.Context, tx *sql.Tx) error {
	for _, q := range []string{consoleAccountTable, "PRAGMA user_version=21"} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	return nil
}

// migrateJobFailuresTx adds the failure-cause and restore-abandon tables.
// Existing executions keep no cause: the migration never invents one.
func migrateJobFailuresTx(ctx context.Context, tx *sql.Tx) error {
	for _, q := range []string{jobFailureTable, restoreAbandonTable, "PRAGMA user_version=20"} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	return nil
}

// migrateJobTimesTx adds the terminal-time table. Existing jobs keep no
// time: the migration never invents one.
func migrateJobTimesTx(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, jobTimesTable); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "PRAGMA user_version=19")
	return err
}

// dbBackupTable is the durable database backup record: the qualified engine,
// the bound start position (LSN and timeline) and the needed log-chain range
// with bounded spool limits. The record is evidence, never an execution
// permission.
var dbBackupTable = `CREATE TABLE db_backups (
 job_id TEXT PRIMARY KEY NOT NULL REFERENCES job_runs(job_id) ON DELETE RESTRICT,
 engine TEXT NOT NULL CHECK(engine IN ('postgresql')),
 engine_version TEXT NOT NULL CHECK(length(engine_version) BETWEEN 1 AND 32),
 start_lsn TEXT NOT NULL CHECK(length(start_lsn) BETWEEN 1 AND 32 AND start_lsn NOT GLOB '*[^0-9A-F/]*'),
 timeline INTEGER NOT NULL CHECK(timeline>=1),
 wal_start TEXT NOT NULL CHECK(length(wal_start) BETWEEN 1 AND 32 AND wal_start NOT GLOB '*[^0-9A-F/]*'),
 wal_end TEXT NOT NULL CHECK(length(wal_end) BETWEEN 1 AND 32 AND wal_end NOT GLOB '*[^0-9A-F/]*'),
 spool_max_bytes INTEGER NOT NULL CHECK(spool_max_bytes>0),
 created INTEGER NOT NULL CHECK(created>0)
) STRICT`

var tablesV17 = func() map[string]string {
	r := map[string]string{}
	for k, v := range tablesV16 {
		r[k] = v
	}
	r["db_backups"] = dbBackupTable
	return r
}()

// pruneRequestTable is the durable prune intent: one queued prune job with
// the retention parameters its execution must apply. The request is a durable
// admission record, never a deletion permission.
var pruneRequestTable = `CREATE TABLE prune_requests (
 job_id TEXT PRIMARY KEY NOT NULL REFERENCES job_runs(job_id) ON DELETE RESTRICT,
 policy_id TEXT NOT NULL CHECK(length(policy_id) BETWEEN 1 AND 64 AND policy_id GLOB '[a-z0-9]*' AND policy_id NOT GLOB '*[^a-z0-9_-]*'),
 window_seconds INTEGER NOT NULL CHECK(window_seconds BETWEEN 60 AND 315360000),
 keep_last INTEGER NOT NULL CHECK(keep_last>=0),
 created INTEGER NOT NULL CHECK(created>0)
) STRICT`

var tablesV16 = func() map[string]string {
	r := map[string]string{}
	for k, v := range tablesV15 {
		r[k] = v
	}
	r["prune_requests"] = pruneRequestTable
	r["vault_events"] = strings.Replace(tablesV15["vault_events"], "'retention.unpinned'", "'retention.unpinned','retention.requested'", 1)
	return r
}()

// migrateRetentionPinsTx rebuilds the change-ledger action catalog and adds
// the durable retention pin table. The verified rename/copy pattern
// preserves every existing event byte-for-byte.
func migrateRetentionPinsTx(ctx context.Context, tx *sql.Tx) error {
	for _, q := range []string{retentionPinTable, "ALTER TABLE vault_events RENAME TO before_pin_events", tablesV15["vault_events"], "INSERT INTO vault_events SELECT * FROM before_pin_events", "DROP TABLE before_pin_events", "PRAGMA user_version=15"} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	return nil
}

// migratePruneRequestsTx rebuilds the change-ledger action catalog and adds
// the durable prune request table. The verified rename/copy pattern
// preserves every existing event byte-for-byte.
func migratePruneRequestsTx(ctx context.Context, tx *sql.Tx) error {
	for _, q := range []string{pruneRequestTable, "ALTER TABLE vault_events RENAME TO before_prune_events", tablesV16["vault_events"], "INSERT INTO vault_events SELECT * FROM before_prune_events", "DROP TABLE before_prune_events", "PRAGMA user_version=16"} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	return nil
}

// migrateDbBackupsTx adds the durable database backup record table. The
// verified rename/copy pattern preserves every existing event byte-for-byte;
// no new ledger actions are introduced, so vault_events is rebuilt from the
// unchanged schema 16 catalog.
func migrateDbBackupsTx(ctx context.Context, tx *sql.Tx) error {
	for _, q := range []string{dbBackupTable, "PRAGMA user_version=17"} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	return nil
}

// migrateDenialEventsTx rebuilds the change-ledger action catalog so failed
// security-relevant accesses become acknowledged vault events. The verified
// rename/copy pattern preserves every existing event byte-for-byte.
// migrateSourceSelectionTx adds the qualified per-policy file selection
// table. No new ledger actions are introduced, so vault_events is unchanged.
func migrateSourceSelectionTx(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, sourceSelectionTable); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "PRAGMA user_version=18")
	return err
}

func migrateDenialEventsTx(ctx context.Context, tx *sql.Tx) error {
	for _, q := range []string{"ALTER TABLE vault_events RENAME TO before_denial_events", tablesV14["vault_events"], "INSERT INTO vault_events SELECT * FROM before_denial_events", "DROP TABLE before_denial_events", "PRAGMA user_version=14"} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	return nil
}

func migrateInitial(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, name := range []string{"sources", "targets", "policies", "jobs", "job_runs", "job_locks", "schedules", "retention_pins", "prune_requests", "db_backups", "policy_selection", "job_times", "job_failures", "restore_abandons", "backup_stats"} {
		if _, err = tx.ExecContext(ctx, tables[name]); err != nil {
			return err
		}
	}
	for _, name := range identityTables {
		if _, err = tx.ExecContext(ctx, tables[name]); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO identity_denials VALUES(1,0,0)"); err != nil {
		return err
	}
	for _, q := range []string{consoleAccountTable, applianceSetupTable, consoleOnetimeTable, consoleRecoveryTable} {
		if _, err = tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	for _, name := range poolTables {
		if _, err = tx.ExecContext(ctx, tables[name]); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, dispatchTable); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, admissionTable); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, restoreRequestTable); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, restoreRejectionTable); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, catalogRequestTable); err != nil {
		return err
	}
	for _, name := range vaultTables {
		if _, err = tx.ExecContext(ctx, tables[name]); err != nil {
			return err
		}
	}
	if err = migrateAuditTx(ctx, tx, ""); err != nil {
		return err
	}
	for _, name := range ledgerAdditions {
		if _, err = tx.ExecContext(ctx, tables[name]); err != nil {
			return err
		}
	}
	for _, query := range []string{fmt.Sprintf("PRAGMA application_id=%d", applicationID), fmt.Sprintf("PRAGMA user_version=%d", schemaVersion)} {
		if _, err = tx.ExecContext(ctx, query); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func validateSchema(ctx context.Context, db *sql.DB) error {
	return validateVersion(ctx, db, schemaVersion)
}

type schemaReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

// validateVersion checks the schema and every record.
func validateVersion(ctx context.Context, db schemaReader, expected int) error {
	if err := validateDefinition(ctx, db, expected); err != nil {
		return err
	}
	return validateContents(ctx, db, expected)
}

// validateDefinition checks version and tables without reading the records.
func validateDefinition(ctx context.Context, db schemaReader, expected int) error {
	definitions := tables
	if expected == 1 {
		definitions = tablesV1
	} else if expected == 2 {
		definitions = tablesV2
	} else if expected == 3 {
		definitions = tablesV3
	} else if expected == 4 {
		definitions = tablesV4
	} else if expected == 5 {
		definitions = tablesV5
	} else if expected == 6 {
		definitions = tablesV6
	} else if expected == 7 {
		definitions = tablesV7
	} else if expected == 8 {
		definitions = tablesV8
	} else if expected == 9 {
		definitions = tablesV9
	} else if expected == 10 {
		definitions = tablesV10
	} else if expected == 11 {
		definitions = tablesV11
	} else if expected == 12 {
		definitions = tablesV12
	} else if expected == 13 {
		definitions = tablesV13
	} else if expected == 14 {
		definitions = tablesV14
	} else if expected == 15 {
		definitions = tablesV15
	} else if expected == 16 {
		definitions = tablesV16
	} else if expected == 17 {
		definitions = tablesV17
	} else if expected == 18 {
		definitions = tablesV18
	} else if expected == 19 {
		definitions = tablesV19
	} else if expected == 20 {
		definitions = tablesV20
	} else if expected == 21 {
		definitions = tablesV21
	} else if expected == 22 {
		definitions = tablesV22
	} else if expected == 23 {
		definitions = tablesV23
	} else if expected == 24 {
		definitions = tablesV24
	} else if expected == 25 {
		definitions = tablesV25
	} else if expected == 26 {
		definitions = tablesV26
	}
	var app, version int
	var pageSize int
	if err := db.QueryRowContext(ctx, "PRAGMA page_size").Scan(&pageSize); err != nil || pageSize != 4096 {
		return errors.New("unsupported state page size")
	}
	if err := db.QueryRowContext(ctx, "PRAGMA application_id").Scan(&app); err != nil {
		return err
	}
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if app != applicationID || version != expected {
		return errors.New("foreign or unsupported state schema")
	}
	rows, err := db.QueryContext(ctx, "SELECT type,name,sql FROM sqlite_schema WHERE name NOT LIKE 'sqlite_%'")
	if err != nil {
		return err
	}
	seen := 0
	for rows.Next() {
		var kind, name, definition string
		if err = rows.Scan(&kind, &name, &definition); err != nil {
			break
		}
		if definitions[name] == "" || kind != schemaKind(definitions[name]) || strings.Join(strings.Fields(definition), " ") != strings.Join(strings.Fields(definitions[name]), " ") {
			err = errors.New("unrecognized state schema")
			break
		}
		seen++
	}
	rowErr := rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	if rowErr != nil {
		return rowErr
	}
	if seen != len(definitions) {
		return errors.New("incomplete state schema")
	}
	return nil
}

func validateContents(ctx context.Context, db schemaReader, expected int) error {
	var integrity string
	if err := db.QueryRowContext(ctx, "PRAGMA integrity_check(1)").Scan(&integrity); err != nil || integrity != "ok" {
		return errors.New("state integrity check failed")
	}
	rows, err := db.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		return err
	}
	hasViolation := rows.Next()
	rowErr := rows.Err()
	rows.Close()
	if hasViolation || rowErr != nil {
		return errors.New("state references invalid")
	}
	for _, name := range []string{"sources", "targets", "policies", "jobs"} {
		var count int
		limit := maxObjects
		if name == "jobs" {
			limit = maxJobs
		}
		if err = db.QueryRowContext(ctx, "SELECT count(*) FROM "+name).Scan(&count); err != nil || count > limit {
			return errors.New("state object limit exceeded")
		}
	}
	if expected >= 2 {
		if err = validateJobs(ctx, db); err != nil {
			return err
		}
	}
	if expected >= 3 {
		if err = validateIdentities(ctx, db); err != nil {
			return err
		}
	}
	if expected >= 4 {
		if err = validateVault(ctx, db); err != nil {
			return err
		}
	}
	if expected >= 8 {
		if err = validatePools(ctx, db); err != nil {
			return err
		}
	}
	if expected >= 9 {
		if err = validateDispatches(ctx, db); err != nil {
			return err
		}
	}
	if expected >= 10 {
		if err = validateAdmissions(ctx, db); err != nil {
			return err
		}
	}
	if expected >= 11 {
		if err = validateRestoreRequests(ctx, db); err != nil {
			return err
		}
	}
	if expected >= 12 {
		if err = validateRestoreRejections(ctx, db); err != nil {
			return err
		}
	}
	if expected >= 13 {
		if err = validateCatalogRequests(ctx, db); err != nil {
			return err
		}
	}
	if expected >= 20 {
		if err = validateJobFailures(ctx, db); err != nil {
			return err
		}
	}
	if expected >= 21 {
		if err = validateConsoleAccounts(ctx, db); err != nil {
			return err
		}
	}
	if expected >= 25 {
		if err := validateDenialGroups(ctx, db); err != nil {
			return err
		}
	}
	if expected >= 5 {
		return validateAudit(ctx, db)
	}
	return nil
}
