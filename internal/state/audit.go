package state

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"time"

	"ur-backupos/internal/auditwire"
	"ur-backupos/internal/strictjson"
)

var errAudit = errors.New("external audit confirmation unavailable")

const maxAuditReceipts = 65536

// quotaAlarm flips at nine tenths of any bounded ledger so approaching limits
// surface before mutations block. Integer math, no float.
func quotaAlarm(vault, identity, receipts int64) bool {
	return vault*10 >= maxVaultEvents*9 || identity*10 >= maxIdentityEvents*9 || receipts*10 >= maxAuditReceipts*9
}

var auditTables = []string{"audit_control", "audit_pending", "audit_receipts"}
var auditSchema = map[string]string{
	"audit_control":  `CREATE TABLE audit_control (id INTEGER PRIMARY KEY NOT NULL CHECK(id=1), instance TEXT NOT NULL CHECK(length(instance)=32), epoch INTEGER NOT NULL CHECK(epoch BETWEEN 1 AND 1000000), vault_archived INTEGER NOT NULL CHECK(vault_archived>=0), identity_archived INTEGER NOT NULL CHECK(identity_archived>=0), restore_id TEXT NOT NULL CHECK(length(restore_id) IN (0,32)), snapshot TEXT NOT NULL CHECK(length(snapshot) IN (0,64)), admin_key TEXT NOT NULL CHECK(length(admin_key) IN (0,64)), grant BLOB NOT NULL CHECK(length(grant)<=16384), required INTEGER NOT NULL CHECK(required IN (0,1))) STRICT`,
	"audit_pending":  `CREATE TABLE audit_pending (id INTEGER PRIMARY KEY NOT NULL CHECK(id=1), payload BLOB NOT NULL CHECK(length(payload) BETWEEN 1 AND 4194304)) STRICT`,
	"audit_receipts": `CREATE TABLE audit_receipts (id TEXT PRIMARY KEY NOT NULL CHECK(length(id)=32), kind TEXT NOT NULL CHECK(kind IN ('batch','recovery')), epoch INTEGER NOT NULL CHECK(epoch BETWEEN 1 AND 1000000), digest TEXT NOT NULL CHECK(length(digest)=64), vault_through INTEGER NOT NULL CHECK(vault_through>=0), identity_through INTEGER NOT NULL CHECK(identity_through>=0)) STRICT`,
}

type AuditInfo struct {
	WitnessRequired    bool             `json:"witness_required"`
	Instance           string           `json:"instance"`
	Epoch              int64            `json:"epoch"`
	VaultArchived      int64            `json:"vault_archived"`
	IdentityArchived   int64            `json:"identity_archived"`
	RestoreID          string           `json:"restore_id,omitempty"`
	Snapshot           string           `json:"snapshot,omitempty"`
	AdminKey           string           `json:"admin_key,omitempty"`
	Grant              *auditwire.Grant `json:"grant,omitempty"`
	VaultLocal         int64            `json:"vault_local"`
	IdentityLocal      int64            `json:"identity_local"`
	PublicationPending bool             `json:"publication_pending"`
	VaultEventsUsed    int64            `json:"vault_events_used"`
	IdentityEventsUsed int64            `json:"identity_events_used"`
	AuditReceiptsUsed  int64            `json:"audit_receipts_used"`
	QuotaAlarm         bool             `json:"quota_alarm"`
}
type AuditSink interface {
	Fingerprint() string
	Head(context.Context) (auditwire.Head, error)
	Publish(context.Context, auditwire.Batch) (auditwire.Receipt, error)
}

func snapshotHash(data []byte) string { sum := sha256.Sum256(data); return hex.EncodeToString(sum[:]) }
func migrateAuditTx(ctx context.Context, tx *sql.Tx, snapshot string) error {
	for _, name := range auditTables {
		if _, err := tx.ExecContext(ctx, tables[name]); err != nil {
			return err
		}
	}
	restore := ""
	var pending int
	if err := tx.QueryRowContext(ctx, "SELECT coalesce(max(recovery_pending),0) FROM vault_config").Scan(&pending); err != nil {
		return err
	}
	if pending != 0 {
		restore = randomID()
		if !auditwire.Hex(snapshot, 32) {
			return errAudit
		}
	} else {
		snapshot = ""
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO audit_control VALUES(1,?,1,0,0,?,?, '',X'',0)", randomID(), restore, snapshot); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "PRAGMA user_version=5")
	return err
}
func auditInfo(ctx context.Context, db schemaReader) (s AuditInfo, err error) {
	var raw []byte
	err = db.QueryRowContext(ctx, "SELECT instance,epoch,vault_archived,identity_archived,restore_id,snapshot,admin_key,grant,required FROM audit_control WHERE id=1").Scan(&s.Instance, &s.Epoch, &s.VaultArchived, &s.IdentityArchived, &s.RestoreID, &s.Snapshot, &s.AdminKey, &raw, &s.WitnessRequired)
	if err != nil || !auditwire.Hex(s.Instance, 16) || s.Epoch < 1 || s.Epoch > 1000000 || s.VaultArchived < 0 || s.IdentityArchived < 0 || s.VaultArchived > auditwire.MaxSequence || s.IdentityArchived > auditwire.MaxSequence {
		return s, errAudit
	}
	if s.RestoreID != "" && (!auditwire.Hex(s.RestoreID, 16) || !auditwire.Hex(s.Snapshot, 32)) {
		return s, errAudit
	}
	if s.AdminKey != "" && !auditwire.Hex(s.AdminKey, 32) {
		return s, errAudit
	}
	if len(raw) != 0 {
		var g auditwire.Grant
		if strictjson.Decode(raw, &g) != nil || !g.RecoveryRequest.Valid() || !auditwire.Hex(g.Authority, 32) || g.Instance != s.Instance || g.Epoch != s.Epoch || g.RestoreID != s.RestoreID || g.Snapshot != s.Snapshot || !auditwire.Hex(g.ID, 16) || s.AdminKey == "" {
			return s, errAudit
		}
		s.Grant = &g
	}
	return
}
func (s *Store) AuditStatus(ctx context.Context) (out AuditInfo, err error) {
	err = s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var e error
		out, e = auditInfo(ctx, tx)
		if e != nil {
			return e
		}
		var pending int
		if tx.QueryRowContext(ctx, "SELECT coalesce((SELECT max(seq) FROM vault_events),0),coalesce((SELECT max(seq) FROM identity_events),0),(SELECT count(*) FROM audit_pending),(SELECT count(*) FROM audit_receipts)").Scan(&out.VaultLocal, &out.IdentityLocal, &pending, &out.AuditReceiptsUsed) != nil {
			return errAudit
		}
		if out.VaultEventsUsed, e = ledgerUsed(ctx, tx, "vault_events"); e != nil {
			return errAudit
		}
		if out.IdentityEventsUsed, e = ledgerUsed(ctx, tx, "identity_events"); e != nil {
			return errAudit
		}
		out.PublicationPending = pending != 0
		out.QuotaAlarm = quotaAlarm(out.VaultEventsUsed, out.IdentityEventsUsed, out.AuditReceiptsUsed)
		return nil
	})
	return
}
func pendingBatch(ctx context.Context, tx schemaReader) (auditwire.Batch, error) {
	var raw []byte
	var b auditwire.Batch
	err := tx.QueryRowContext(ctx, "SELECT payload FROM audit_pending WHERE id=1").Scan(&raw)
	if err != nil {
		return b, err
	}
	if strictjson.Decode(raw, &b) != nil || !b.Valid() {
		return b, errAudit
	}
	a, e := auditInfo(ctx, tx)
	if e != nil || b.Instance != a.Instance || b.Epoch != a.Epoch || b.BaseVault != a.VaultArchived || b.BaseIdentity != a.IdentityArchived {
		return b, errAudit
	}
	actual := b
	actual.Vault = nil
	actual.Identity = nil
	v, i := b.Through()
	if e = loadAuditEvents(ctx, tx, &actual, v, i); e != nil {
		return b, e
	}
	want, _, e := auditwire.Digest(b)
	got, _, e2 := auditwire.Digest(actual)
	if e != nil || e2 != nil || got != want {
		return b, errAudit
	}
	return b, nil
}
func (s *Store) prepareAudit(ctx context.Context) (out auditwire.Batch, err error) {
	err = s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		b, e := pendingBatch(ctx, tx)
		if e == nil {
			out = b
			return nil
		}
		if e != sql.ErrNoRows {
			return e
		}
		a, e := auditInfo(ctx, tx)
		if e != nil {
			return e
		}
		b = auditwire.Batch{Format: 1, Instance: a.Instance, Epoch: a.Epoch, ID: randomID(), BaseVault: a.VaultArchived, BaseIdentity: a.IdentityArchived}
		if e = loadAuditEvents(ctx, tx, &b, auditwire.MaxSequence, auditwire.MaxSequence); e != nil {
			return e
		}
		if len(b.Vault)+len(b.Identity) == 0 {
			out = b
			return nil
		}
		if !b.Valid() {
			return errAudit
		}
		_, raw, e := auditwire.Digest(b)
		if e != nil || len(raw) > auditwire.MaxBody {
			return errAudit
		}
		if _, e = tx.ExecContext(ctx, "INSERT INTO audit_pending VALUES(1,?)", raw); e != nil {
			return e
		}
		out = b
		return nil
	})
	return
}
func (s *Store) PublishAudit(ctx context.Context, sink AuditSink) error {
	b, err := s.prepareAudit(ctx)
	if err != nil {
		return errAudit
	}
	if len(b.Vault)+len(b.Identity) == 0 {
		h, e := sink.Head(ctx)
		if e != nil || h.Instance != b.Instance || h.Epoch != b.Epoch || h.Writer != sink.Fingerprint() || h.VaultThrough != b.BaseVault || h.IdentityThrough != b.BaseIdentity {
			return errAudit
		}
		return s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
			_, e := tx.ExecContext(ctx, "UPDATE audit_control SET required=1 WHERE id=1")
			return e
		})
	}
	receipt, err := sink.Publish(ctx, b)
	if err != nil {
		return errAudit
	}
	digest, _, err := auditwire.Digest(b)
	v, i := b.Through()
	if err != nil || receipt.Instance != b.Instance || receipt.Epoch != b.Epoch || receipt.ID != b.ID || receipt.Digest != digest || receipt.VaultThrough != v || receipt.IdentityThrough != i {
		return errAudit
	}
	return s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		a, e := auditInfo(ctx, tx)
		if e != nil {
			return e
		}
		stored, e := pendingBatch(ctx, tx)
		if e == sql.ErrNoRows {
			var n int
			if tx.QueryRowContext(ctx, "SELECT count(*) FROM audit_receipts WHERE id=? AND digest=?", b.ID, digest).Scan(&n) == nil && n == 1 {
				return nil
			}
			return errAudit
		}
		actual, _, hashErr := auditwire.Digest(stored)
		if e != nil || hashErr != nil || actual != digest || a.Epoch != b.Epoch || a.VaultArchived != b.BaseVault || a.IdentityArchived != b.BaseIdentity {
			return errAudit
		}
		var count int
		if tx.QueryRowContext(ctx, "SELECT count(*) FROM audit_receipts").Scan(&count) != nil || count >= maxAuditReceipts {
			return errAudit
		}
		if _, e = tx.ExecContext(ctx, "INSERT INTO audit_receipts VALUES(?,'batch',?,?,?,?)", b.ID, b.Epoch, digest, v, i); e != nil {
			return e
		}
		for _, q := range []struct {
			sql string
			n   int64
		}{{"DELETE FROM vault_events WHERE seq<?", v}, {"DELETE FROM identity_events WHERE seq<?", i}} {
			if q.n > 0 {
				if _, e = tx.ExecContext(ctx, q.sql, q.n); e != nil {
					return e
				}
			}
		}
		if _, e = tx.ExecContext(ctx, "UPDATE audit_control SET vault_archived=?,identity_archived=?,required=1 WHERE id=1", v, i); e != nil {
			return e
		}
		_, e = tx.ExecContext(ctx, "DELETE FROM audit_pending WHERE id=1")
		return e
	})
}
func validateAudit(ctx context.Context, db schemaReader) error {
	a, err := auditInfo(ctx, db)
	if err != nil {
		return err
	}
	for _, entry := range []struct {
		name string
		max  int
	}{{"audit_control", 1}, {"audit_pending", 1}, {"audit_receipts", 65536}} {
		var count int
		if db.QueryRowContext(ctx, "SELECT count(*) FROM "+entry.name).Scan(&count) != nil || count > entry.max {
			return errAudit
		}
	}
	for _, stream := range []struct {
		name string
		base int64
	}{{"vault_events", a.VaultArchived}, {"identity_events", a.IdentityArchived}} {
		rows, e := db.QueryContext(ctx, "SELECT seq FROM "+stream.name+" ORDER BY seq")
		if e != nil {
			return e
		}
		next := int64(1)
		if stream.base > 0 {
			next = stream.base
		}
		for rows.Next() {
			var n int64
			if rows.Scan(&n) != nil || n != next {
				rows.Close()
				return errAudit
			}
			next++
		}
		e = rows.Err()
		rows.Close()
		if e != nil || (stream.base > 0 && next == stream.base) {
			return errAudit
		}
	}
	if _, e := pendingBatch(ctx, db); e != nil && e != sql.ErrNoRows {
		return errAudit
	}
	return nil
}

func loadAuditEvents(ctx context.Context, db schemaReader, b *auditwire.Batch, vto, ito int64) error {
	rows, e := db.QueryContext(ctx, "SELECT seq,occurred,actor,subject,job_id,action,accepted FROM vault_events WHERE seq>? AND seq<=? ORDER BY seq LIMIT 2048", b.BaseVault, vto)
	if e != nil {
		return e
	}
	for rows.Next() {
		var v VaultEvent
		var stamp int64
		if e = rows.Scan(&v.Sequence, &stamp, &v.Actor, &v.Subject, &v.JobID, &v.Action, &v.Accepted); e != nil {
			break
		}
		v.Occurred = time.Unix(stamp, 0).UTC()
		b.Vault = append(b.Vault, v)
	}
	readErr := rows.Err()
	rows.Close()
	if e != nil || readErr != nil {
		return errAudit
	}
	rows, e = db.QueryContext(ctx, "SELECT seq,occurred,actor,subject,action FROM identity_events WHERE seq>? AND seq<=? ORDER BY seq LIMIT 2048", b.BaseIdentity, ito)
	if e != nil {
		return e
	}
	for rows.Next() {
		var v IdentityEvent
		if e = rows.Scan(&v.Sequence, &v.Occurred, &v.Actor, &v.Subject, &v.Action); e != nil {
			break
		}
		b.Identity = append(b.Identity, v)
	}
	readErr = rows.Err()
	rows.Close()
	if e != nil || readErr != nil {
		return errAudit
	}

	return nil
}
