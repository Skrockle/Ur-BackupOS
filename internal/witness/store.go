// Package witness is an independently administered append-only metadata sink.
// It never receives credentials, vault ciphertext or private signing keys.
package witness

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
	"ur-backupos/internal/auditwire"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/strictjson"
)

var rejected = errors.New("independent audit operation rejected")

const maxRecords = 131072

var definitions = map[string]string{
	"meta":    `CREATE TABLE meta (id INTEGER PRIMARY KEY NOT NULL CHECK(id=1), head BLOB NOT NULL CHECK(length(head) BETWEEN 1 AND 16384)) STRICT`,
	"records": `CREATE TABLE records (id TEXT PRIMARY KEY NOT NULL CHECK(length(id)=32), kind TEXT NOT NULL CHECK(kind IN ('batch','recovery')), actor TEXT NOT NULL CHECK(length(actor)=64), digest TEXT NOT NULL CHECK(length(digest)=64), payload BLOB NOT NULL CHECK(length(payload) BETWEEN 1 AND 4194304), response BLOB NOT NULL CHECK(length(response) BETWEEN 1 AND 16384)) STRICT`,
}

type Store struct {
	db   *sql.DB
	lock *os.File
	gate chan struct{}
}

func Initialize(ctx context.Context, dir, instance, writer string) (*Store, error) {
	if !auditwire.Hex(instance, 16) || !auditwire.Hex(writer, 32) {
		return nil, rejected
	}
	return open(ctx, dir, &auditwire.Head{Instance: instance, Epoch: 1, Writer: writer})
}
func Open(ctx context.Context, dir string) (*Store, error) { return open(ctx, dir, nil) }
func open(ctx context.Context, dir string, initial *auditwire.Head) (result *Store, err error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if ctx.Err() != nil {
		return nil, rejected
	}
	dir, err = privatefs.Destination(dir)
	if err != nil {
		return nil, err
	}
	if initial != nil {
		if err = os.Mkdir(dir, 0700); err != nil {
			return nil, rejected
		}
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || !privatefs.PrivateOwned(info) {
		return nil, rejected
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, rejected
	}
	defer root.Close()
	lock, err := privatefs.Lock(root, "witness.lock")
	if err != nil {
		return nil, err
	}
	s := &Store{lock: lock, gate: make(chan struct{}, 1)}
	defer func() {
		if err != nil {
			if s.db != nil {
				_ = s.db.Close()
			}
			_ = lock.Close()
		}
	}()
	if initial != nil {
		f, e := root.OpenFile("witness.db", os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
		if e != nil {
			return nil, rejected
		}
		if e = f.Close(); e != nil {
			return nil, rejected
		}
	}
	for _, name := range []string{"witness.db", "witness.db-wal", "witness.db-shm"} {
		st, e := root.Lstat(name)
		if os.IsNotExist(e) && name != "witness.db" {
			continue
		}
		if e != nil || !st.Mode().IsRegular() || !privatefs.PrivateOwned(st) || st.Size() > 256<<20 {
			return nil, rejected
		}
	}
	u := url.URL{Scheme: "file", Path: filepath.Join(dir, "witness.db")}
	q := url.Values{}
	q.Set("mode", "rw")
	for _, p := range []string{"journal_mode(WAL)", "synchronous(FULL)", "foreign_keys(ON)", "trusted_schema(OFF)", "busy_timeout(1000)", "max_page_count(65536)"} {
		q.Add("_pragma", p)
	}
	q.Set("_txlock", "immediate")
	u.RawQuery = q.Encode()
	if initial == nil {
		ro := url.URL{Scheme: "file", Path: filepath.Join(dir, "witness.db")}
		ro.RawQuery = "mode=ro&_pragma=trusted_schema(OFF)"
		check, e := sql.Open("sqlite", ro.String())
		if e != nil {
			return nil, rejected
		}
		check.SetMaxOpenConns(1)
		s.db = check
		e = s.validate(ctx)
		closeErr := check.Close()
		s.db = nil
		if e != nil || closeErr != nil {
			return nil, rejected
		}
	}
	s.db, err = sql.Open("sqlite", u.String())
	if err != nil {
		return nil, rejected
	}
	s.db.SetMaxOpenConns(1)
	if initial != nil {
		tx, e := s.db.BeginTx(ctx, nil)
		if e != nil {
			return nil, rejected
		}
		defer tx.Rollback()
		for _, name := range []string{"meta", "records"} {
			if _, e = tx.ExecContext(ctx, definitions[name]); e != nil {
				return nil, rejected
			}
		}
		data, _ := json.Marshal(initial)
		if _, e = tx.ExecContext(ctx, "INSERT INTO meta VALUES(1,?)", data); e != nil {
			return nil, rejected
		}
		for _, sql := range []string{"PRAGMA application_id=1431454295", "PRAGMA user_version=1"} {
			if _, e = tx.ExecContext(ctx, sql); e != nil {
				return nil, rejected
			}
		}
		if e = tx.Commit(); e != nil {
			return nil, rejected
		}
	}
	if err = s.validate(ctx); err != nil {
		return nil, err
	}
	var journal string
	var syncMode, foreignKeys int
	if s.db.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&journal) != nil || journal != "wal" || s.db.QueryRowContext(ctx, "PRAGMA synchronous").Scan(&syncMode) != nil || syncMode != 2 || s.db.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&foreignKeys) != nil || foreignKeys != 1 {
		return nil, rejected
	}
	if initial != nil {
		if err = privatefs.SyncDirectory(dir); err != nil {
			return nil, err
		}
		if err = privatefs.SyncDirectory(filepath.Dir(dir)); err != nil {
			return nil, err
		}
	}
	return s, nil
}
func (s *Store) tx(ctx context.Context, fn func(context.Context, *sql.Tx) error) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	select {
	case s.gate <- struct{}{}:
		defer func() { <-s.gate }()
	case <-ctx.Done():
		return rejected
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return rejected
	}
	defer tx.Rollback()
	if err = fn(ctx, tx); err != nil {
		return rejected
	}
	if err = tx.Commit(); err != nil {
		return rejected
	}
	return nil
}
func readHead(ctx context.Context, tx *sql.Tx) (auditwire.Head, error) {
	var data []byte
	var h auditwire.Head
	err := tx.QueryRowContext(ctx, "SELECT head FROM meta WHERE id=1").Scan(&data)
	if err != nil || strictjson.Decode(data, &h) != nil || !h.Valid() {
		return h, rejected
	}
	return h, nil
}
func (s *Store) Head(ctx context.Context) (h auditwire.Head, err error) {
	err = s.tx(ctx, func(ctx context.Context, tx *sql.Tx) error { var e error; h, e = readHead(ctx, tx); return e })
	return
}
func record(ctx context.Context, tx *sql.Tx, id, kind, actor, digest string, payload []byte, response any, h auditwire.Head) error {
	var count int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM records").Scan(&count); err != nil || count >= maxRecords {
		return rejected
	}
	body, err := json.Marshal(response)
	if err != nil {
		return rejected
	}
	head, err := json.Marshal(h)
	if err != nil {
		return rejected
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO records VALUES(?,?,?,?,?,?)", id, kind, actor, digest, payload, body); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "UPDATE meta SET head=? WHERE id=1", head)
	return err
}
func (s *Store) Accept(ctx context.Context, writer string, b auditwire.Batch) (receipt auditwire.Receipt, err error) {
	if !b.Valid() {
		return receipt, rejected
	}
	digest, payload, e := auditwire.Digest(b)
	if e != nil || len(payload) > auditwire.MaxBody {
		return receipt, rejected
	}
	err = s.tx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		h, e := readHead(ctx, tx)
		if e != nil || h.Instance != b.Instance || h.Writer != writer || h.Epoch != b.Epoch {
			return rejected
		}
		var previous, kind string
		var response []byte
		e = tx.QueryRowContext(ctx, "SELECT digest,kind,response FROM records WHERE id=?", b.ID).Scan(&previous, &kind, &response)
		if e == nil {
			if previous != digest || kind != "batch" || strictjson.Decode(response, &receipt) != nil {
				return rejected
			}
			return nil
		}
		if e != sql.ErrNoRows {
			return rejected
		}
		if b.BaseVault != h.VaultThrough || b.BaseIdentity != h.IdentityThrough {
			return rejected
		}
		v, i := b.Through()
		receipt = auditwire.Receipt{Instance: b.Instance, Epoch: b.Epoch, ID: b.ID, Digest: digest, VaultThrough: v, IdentityThrough: i}
		h.VaultThrough = v
		h.IdentityThrough = i
		return record(ctx, tx, b.ID, "batch", writer, digest, payload, receipt, h)
	})
	return
}
func (s *Store) Recover(ctx context.Context, actor string, r auditwire.RecoveryRequest) (grant auditwire.Grant, err error) {
	if !r.Valid() || !auditwire.Hex(actor, 32) {
		return grant, rejected
	}
	digest, payload, e := auditwire.Digest(r)
	if e != nil {
		return grant, rejected
	}
	err = s.tx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		h, e := readHead(ctx, tx)
		if e != nil || h.Instance != r.Instance {
			return rejected
		}
		var previous, kind string
		var response []byte
		e = tx.QueryRowContext(ctx, "SELECT digest,kind,response FROM records WHERE id=?", r.RestoreID).Scan(&previous, &kind, &response)
		if e == nil {
			if previous != digest || kind != "recovery" || strictjson.Decode(response, &grant) != nil || h.Grant == nil || h.Grant.ID != grant.ID {
				return rejected
			}
			return nil
		}
		if e != sql.ErrNoRows {
			return rejected
		}
		if r.SourceEpoch > h.Epoch || h.Epoch >= 1000000 || r.Writer == h.Writer || (h.Grant != nil && r.Admin == h.Grant.Admin) {
			return rejected
		}
		grant = auditwire.Grant{Authority: actor, RecoveryRequest: r, ID: auditwire.NewID(), Epoch: h.Epoch + 1}
		h.Epoch = grant.Epoch
		h.Writer = r.Writer
		h.Grant = &grant
		h.VaultThrough = r.BaseVault
		h.IdentityThrough = r.BaseIdentity
		return record(ctx, tx, r.RestoreID, "recovery", actor, digest, payload, grant, h)
	})
	return
}
func (s *Store) validate(ctx context.Context) error {
	var app, version int
	var integrity string
	if s.db.QueryRowContext(ctx, "PRAGMA application_id").Scan(&app) != nil || app != 1431454295 || s.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version) != nil || version != 1 || s.db.QueryRowContext(ctx, "PRAGMA integrity_check(1)").Scan(&integrity) != nil || integrity != "ok" {
		return rejected
	}
	rows, err := s.db.QueryContext(ctx, "SELECT type,name,sql FROM sqlite_schema WHERE name NOT LIKE 'sqlite_%'")
	if err != nil {
		return rejected
	}
	count := 0
	for rows.Next() {
		var kind, name, sql string
		if rows.Scan(&kind, &name, &sql) != nil || kind != "table" || definitions[name] == "" || strings.Join(strings.Fields(sql), " ") != strings.Join(strings.Fields(definitions[name]), " ") {
			rows.Close()
			return rejected
		}
		count++
	}
	e := rows.Err()
	rows.Close()
	if e != nil || count != 2 {
		return rejected
	}
	var pagesize int
	if s.db.QueryRowContext(ctx, "PRAGMA page_size").Scan(&pagesize) != nil || pagesize != 4096 {
		return rejected
	}
	rows, err = s.db.QueryContext(ctx, "SELECT id,kind,actor,digest,payload,response FROM records")
	if err != nil {
		return rejected
	}
	defer rows.Close()
	count = 0
	for rows.Next() {
		var id, kind, actor, digest string
		var payload, response []byte
		if rows.Scan(&id, &kind, &actor, &digest, &payload, &response) != nil || (!auditwire.Hex(actor, 32) || !validRecord(id, kind, actor, digest, payload, response)) {
			return rejected
		}
		count++
		if count > maxRecords {
			return rejected
		}
	}
	if err = rows.Err(); err != nil {
		return rejected
	}
	if err = rows.Close(); err != nil {
		return rejected
	}
	_, err = s.Head(ctx)
	return err
}

func validRecord(id, kind, actor, digest string, payload, response []byte) bool {
	if !auditwire.Hex(id, 16) || len(payload) > auditwire.MaxBody || len(response) > 16<<10 {
		return false
	}
	switch kind {
	case "batch":
		var b auditwire.Batch
		var r auditwire.Receipt
		if strictjson.Decode(payload, &b) != nil || !b.Valid() || strictjson.Decode(response, &r) != nil {
			return false
		}
		actual, canonical, e := auditwire.Digest(b)
		v, i := b.Through()
		return e == nil && bytes.Equal(canonical, payload) && digest == actual && id == b.ID && r.ID == id && r.Digest == digest && r.Instance == b.Instance && r.Epoch == b.Epoch && r.VaultThrough == v && r.IdentityThrough == i
	case "recovery":
		var r auditwire.RecoveryRequest
		var g auditwire.Grant
		if strictjson.Decode(payload, &r) != nil || !r.Valid() || strictjson.Decode(response, &g) != nil {
			return false
		}
		actual, canonical, e := auditwire.Digest(r)
		return e == nil && bytes.Equal(canonical, payload) && digest == actual && id == r.RestoreID && g.RecoveryRequest == r && g.Authority == actor && auditwire.Hex(g.Authority, 32) && auditwire.Hex(g.ID, 16) && g.Epoch > r.SourceEpoch && g.Epoch <= 1000000
	}
	return false
}

// ReadRecord returns only validated typed metadata. Native owner inspection is
// separate from the append-only collector API and never exposes arbitrary JSON.
func (s *Store) ReadRecord(ctx context.Context, id string) (out json.RawMessage, err error) {
	if !auditwire.Hex(id, 16) {
		return nil, rejected
	}
	err = s.tx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var kind, actor, digest string
		var payload, response []byte
		if tx.QueryRowContext(ctx, "SELECT kind,actor,digest,payload,response FROM records WHERE id=?", id).Scan(&kind, &actor, &digest, &payload, &response) != nil || (!auditwire.Hex(actor, 32) || !validRecord(id, kind, actor, digest, payload, response)) {
			return rejected
		}
		data, e := json.Marshal(struct {
			ID       string          `json:"id"`
			Kind     string          `json:"kind"`
			Actor    string          `json:"actor"`
			Digest   string          `json:"digest"`
			Payload  json.RawMessage `json:"payload"`
			Response json.RawMessage `json:"response"`
		}{id, kind, actor, digest, payload, response})
		if e != nil {
			return e
		}
		out = data
		return nil
	})
	return
}
func (s *Store) Close() error {
	select {
	case s.gate <- struct{}{}:
		defer func() { <-s.gate }()
	case <-time.After(6 * time.Second):
		return rejected
	}
	return errors.Join(s.db.Close(), s.lock.Close())
}
