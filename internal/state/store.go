// Package state owns bounded persistent controller metadata. It never runs jobs.
package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"ur-backupos/internal/identifiers"
	"ur-backupos/internal/privatefs"

	_ "modernc.org/sqlite"
)

type Source struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
}
type Target struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
}
type Policy struct {
	ID       string `json:"id"`
	SourceID string `json:"source_id"`
	TargetID string `json:"target_id"`
}
type Job struct {
	ID              string `json:"id"`
	PolicyID        string `json:"policy_id"`
	State           string `json:"state"`
	Kind            string `json:"kind"`
	ArchiveTargetID string `json:"archive_target_id,omitempty"`
	// FinishedAt is the UTC unix time the job reached a terminal state; zero
	// when unknown (jobs finished before schema 19).
	FinishedAt int64 `json:"finished_at,omitempty"`
	// FailureStage and FailureClass name the bounded cause of the latest
	// failed or uncertain step of the current execution (schema 20).
	FailureStage string `json:"failure_stage,omitempty"`
	FailureClass string `json:"failure_class,omitempty"`
	// Abandoned reports that an operator closed the execution with
	// restore-abandon.
	Abandoned bool `json:"abandoned,omitempty"`
	// Stats is what the engine measured for a succeeded backup (schema 23);
	// the zero value means unknown. Display only.
	Stats BackupStats `json:"stats,omitzero"`
}
type Snapshot struct {
	Sources  []Source `json:"sources"`
	Targets  []Target `json:"targets"`
	Policies []Policy `json:"policies"`
	Jobs     []Job    `json:"jobs"`
}

type Store struct {
	directory string
	db        *sql.DB
	lock      *os.File
	gate      chan struct{}
	closed    bool
	schema    int
	epoch     string
	paused    atomic.Bool
	held      atomic.Bool
	blocked   atomic.Bool
	full      bool           // guarded by gate, see fullMarker
	revoking  []string       // guarded by gate, see UntilRevoked
	copies    sync.WaitGroup // added under gate while open, see Backup
	copying   func()         // tests only: called before every copied step
	watchMu   sync.Mutex
	watching  map[string]map[*context.CancelCauseFunc]bool
	beganMu   sync.Mutex
	began     map[string]time.Time // see OpenJobs
}

// Directory identifies the immutable private state root for trusted path isolation.
func (s *Store) Directory() string { return s.directory }

func Initialize(ctx context.Context, dir string) (*Store, error) { return open(ctx, dir, true) }
func Open(ctx context.Context, dir string) (*Store, error)       { return open(ctx, dir, false) }

func open(ctx context.Context, dir string, create bool) (result *Store, err error) {
	return openVersion(ctx, dir, create, schemaVersion)
}

// OpenInspection retains native ownership/lock/schema checks but performs no
// controller takeover, job fencing, schema initialization or logical writes.
// It refuses a running controller's exclusive lock.
func OpenInspection(ctx context.Context, dir string) (*Store, error) {
	return openVersionMode(ctx, dir, false, schemaVersion, true)
}

const openTimeout = 2 * time.Minute

func openVersion(ctx context.Context, dir string, create bool, version int) (*Store, error) {
	return openVersionMode(ctx, dir, create, version, false)
}

func openVersionMode(ctx context.Context, dir string, create bool, version int, inspection bool) (result *Store, err error) {
	// Every record is checked once, which takes seconds after years of use.
	ctx, cancel := context.WithTimeout(ctx, openTimeout)
	defer cancel()
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	if !nativeSupported() {
		return nil, errors.New("state storage requires qualified Linux or macOS permissions and locks")
	}
	dir, err = canonicalDestination(dir)
	if err != nil {
		return nil, err
	}
	if create {
		if err = os.Mkdir(dir, 0700); err != nil {
			return nil, errors.New("state initialization requires a new directory")
		}
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || !privateOwned(info) {
		return nil, errors.New("state directory must be private and owned")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, errors.New("open state directory")
	}
	defer root.Close()
	lock, err := lockState(root)
	if err != nil {
		return nil, err
	}
	s := &Store{directory: dir, lock: lock, gate: make(chan struct{}, 1), schema: version, epoch: randomID()}
	defer func() {
		if err != nil {
			if s.db != nil {
				_ = s.db.Close()
			}
			_ = lock.Close()
		}
	}()
	if create {
		f, e := root.OpenFile("state.db", os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
		if e != nil {
			return nil, errors.New("create private state file")
		}
		if e = f.Close(); e != nil {
			return nil, errors.New("close initial state file")
		}
	}
	for _, name := range []string{"state.db", "state.db-wal", "state.db-shm"} {
		st, e := root.Lstat(name)
		if os.IsNotExist(e) && name != "state.db" {
			continue
		}
		if e != nil || !st.Mode().IsRegular() || !privateOwned(st) || st.Size() > maxDatabaseBytes {
			return nil, errors.New("invalid private state file")
		}
	}
	path := filepath.Join(dir, "state.db")
	if !create {
		check, e := connect(path, true)
		if e != nil {
			return nil, errors.New("open existing state for validation")
		}
		e = validateVersion(ctx, check, version)
		closeErr := check.Close()
		if e != nil || closeErr != nil {
			return nil, errors.New("existing state schema or integrity rejected")
		}
	}
	s.db, err = connect(path, inspection)
	if err != nil {
		return nil, errors.New("open state database")
	}
	if err = s.db.PingContext(ctx); err != nil {
		return nil, errors.New("initialize state connection")
	}
	if create {
		if err = migrateInitial(ctx, s.db); err != nil {
			return nil, errors.New("initialize state schema")
		}
	}
	// The lock has been held since the full check above, so an existing state
	// needs only its definition compared again on this connection.
	validate := validateDefinition
	if create {
		validate = validateVersion
	}
	if err = validate(ctx, s.db, version); err != nil {
		return nil, errors.New("state schema or integrity rejected")
	}
	var mode string
	var synchronous, foreignKeys int
	if err = s.db.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&mode); err != nil {
		return nil, err
	}
	if err = s.db.QueryRowContext(ctx, "PRAGMA synchronous").Scan(&synchronous); err != nil {
		return nil, err
	}
	if err = s.db.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&foreignKeys); err != nil {
		return nil, err
	}
	if mode != "wal" || synchronous != 2 || foreignKeys != 1 {
		return nil, errors.New("required state durability settings unavailable")
	}
	if _, e := os.Lstat(filepath.Join(dir, fullMarker)); e == nil {
		s.full = true
	}
	if version == schemaVersion && !inspection {
		if _, err = s.db.ExecContext(ctx, "UPDATE job_runs SET state='reconciling',claim_token='',owner_epoch=?,lease_until=0,next_run=0 WHERE state IN ('running','reconciling')", s.epoch); err != nil {
			return nil, errors.New("fence previous controller executions")
		}
	}
	if create {
		if err = syncDirectory(dir); err != nil {
			return nil, err
		}
		if err = syncDirectory(filepath.Dir(dir)); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// Resolve parents once and reject ancestors writable by untrusted principals.
// Root/user-owned sticky directories such as /tmp preserve child ownership.
func canonicalDestination(path string) (string, error) {
	return privatefs.Destination(path)
}

func connect(path string, readonly bool) (*sql.DB, error) {
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(path)}
	q := url.Values{}
	q.Set("mode", "rw")
	pragmas := []string{"busy_timeout(1000)", "foreign_keys(ON)", "trusted_schema(OFF)", "temp_store(MEMORY)"}
	if readonly {
		q.Set("mode", "ro")
		pragmas = append(pragmas, "query_only(ON)")
	} else {
		pragmas = append(pragmas, "journal_mode(WAL)", "synchronous(FULL)", maxPagesPragma())
		q.Set("_txlock", "immediate")
	}
	for _, pragma := range pragmas {
		q.Add("_pragma", pragma)
	}
	u.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	return db, nil
}

func pageLimitPragma(pages int) string { return fmt.Sprintf("max_page_count(%d)", pages) }

func (s *Store) acquire(ctx context.Context) error {
	select {
	case s.gate <- struct{}{}:
		if s.closed {
			<-s.gate
			return errors.New("state is closed")
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (s *Store) release() { <-s.gate }
func (s *Store) Close() error {
	s.gate <- struct{}{}
	defer s.release()
	if s.closed {
		return nil
	}
	s.closed = true
	s.copies.Wait()
	err := s.db.Close()
	lockErr := s.lock.Close()
	if err != nil {
		return errors.New("close state database")
	}
	if lockErr != nil {
		return errors.New("release state lock not confirmed")
	}
	return nil
}

func validID(id string) bool {
	return identifiers.Valid(id)
}
func (s *Store) CreateSource(ctx context.Context, v Source) error {
	if !validSource(v) {
		return errors.New("invalid source metadata")
	}
	return s.insert(ctx, "sources", "INSERT INTO sources(id,kind) VALUES(?,?)", v.ID, v.Kind)
}
func validSource(v Source) bool {
	return validID(v.ID) && (v.Kind == "linux" || v.Kind == "windows" || v.Kind == "qnap" || v.Kind == "unraid" || v.Kind == "macos")
}
func (s *Store) CreateTarget(ctx context.Context, v Target) error {
	if !validTarget(v) {
		return errors.New("invalid target metadata")
	}
	return s.insert(ctx, "targets", "INSERT INTO targets(id,kind) VALUES(?,?)", v.ID, v.Kind)
}
func validTarget(v Target) bool {
	return validID(v.ID) && (v.Kind == "local" || v.Kind == "usb" || v.Kind == "s3")
}
func (s *Store) CreatePolicy(ctx context.Context, v Policy) error {
	if !validPolicy(v) {
		return errors.New("invalid policy metadata")
	}
	return s.insert(ctx, "policies", "INSERT INTO policies(id,source_id,target_id) VALUES(?,?,?)", v.ID, v.SourceID, v.TargetID)
}
func validPolicy(v Policy) bool { return validID(v.ID) && validID(v.SourceID) && validID(v.TargetID) }
func (s *Store) Enqueue(ctx context.Context, v Job) error {
	if !validID(v.ID) || !validID(v.PolicyID) || (v.State != "" && v.State != "queued") {
		return errors.New("invalid queued job")
	}
	return s.submit(ctx, v)
}
func (s *Store) insert(ctx context.Context, table, query string, args ...any) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := s.acquire(ctx); err != nil {
		return err
	}
	defer s.release()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return errors.New("begin state transaction")
	}
	defer tx.Rollback()
	if err = insertMetadataTx(ctx, tx, table, query, args...); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return errors.New("state commit not confirmed")
	}
	return nil
}

func insertMetadataTx(ctx context.Context, tx *sql.Tx, table, query string, args ...any) error {
	var count int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&count); err != nil || count >= maxObjects {
		return errors.New("state object limit reached")
	}
	if _, err := tx.ExecContext(ctx, query, args...); err != nil {
		return errors.New("state mutation rejected")
	}
	return nil
}

func (s *Store) Snapshot(ctx context.Context) (Snapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := s.acquire(ctx); err != nil {
		return Snapshot{}, err
	}
	defer s.release()
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Snapshot{}, errors.New("begin state snapshot")
	}
	defer tx.Rollback()
	result := Snapshot{Sources: []Source{}, Targets: []Target{}, Policies: []Policy{}, Jobs: []Job{}}
	read := func(query string, scan func(*sql.Rows) error) error {
		rows, err := tx.QueryContext(ctx, query)
		if err != nil {
			return err
		}
		defer rows.Close()
		count := 0
		for rows.Next() {
			count++
			if count > maxJobs {
				return errors.New("state snapshot too large")
			}
			if err = scan(rows); err != nil {
				return err
			}
		}
		return rows.Err()
	}
	if err = read("SELECT id,kind FROM sources ORDER BY id", func(r *sql.Rows) error {
		var v Source
		if err := r.Scan(&v.ID, &v.Kind); err != nil {
			return err
		}
		result.Sources = append(result.Sources, v)
		return nil
	}); err != nil {
		return Snapshot{}, errors.New("read source state")
	}
	if err = read("SELECT id,kind FROM targets ORDER BY id", func(r *sql.Rows) error {
		var v Target
		if err := r.Scan(&v.ID, &v.Kind); err != nil {
			return err
		}
		result.Targets = append(result.Targets, v)
		return nil
	}); err != nil {
		return Snapshot{}, errors.New("read target state")
	}
	if err = read("SELECT id,source_id,target_id FROM policies ORDER BY id", func(r *sql.Rows) error {
		var v Policy
		if err := r.Scan(&v.ID, &v.SourceID, &v.TargetID); err != nil {
			return err
		}
		result.Policies = append(result.Policies, v)
		return nil
	}); err != nil {
		return Snapshot{}, errors.New("read policy state")
	}
	jobQuery := "SELECT j.id,j.policy_id,r.state,r.kind,coalesce(r.archive_target_id,''),0 FROM jobs j JOIN job_runs r ON r.job_id=j.id ORDER BY j.id"
	if s.schema >= 19 {
		jobQuery = "SELECT j.id,j.policy_id,r.state,r.kind,coalesce(r.archive_target_id,''),coalesce(t.finished,0),'','',0 FROM jobs j JOIN job_runs r ON r.job_id=j.id LEFT JOIN job_times t ON t.job_id=j.id ORDER BY j.id"
	}
	if s.schema >= 20 {
		jobQuery = "SELECT j.id,j.policy_id,r.state,r.kind,coalesce(r.archive_target_id,''),coalesce(t.finished,0),coalesce(f.stage,''),coalesce(f.class,''),a.job_id IS NOT NULL FROM jobs j JOIN job_runs r ON r.job_id=j.id LEFT JOIN job_times t ON t.job_id=j.id LEFT JOIN job_failures f ON f.job_id=j.id AND f.execution_id=r.execution_id LEFT JOIN restore_abandons a ON a.job_id=j.id ORDER BY j.id"
	}
	if s.schema >= 23 {
		jobQuery = strings.Replace(jobQuery, " FROM jobs j", ",coalesce(b.started,0),coalesce(b.ended,0),coalesce(b.total_bytes,0),coalesce(b.added_bytes,0),coalesce(b.files,0) FROM jobs j", 1)
		jobQuery = strings.Replace(jobQuery, " ORDER BY", " LEFT JOIN backup_stats b ON b.job_id=j.id ORDER BY", 1)
	}
	if err = read(jobQuery, func(r *sql.Rows) error {
		var v Job
		var err error
		if s.schema >= 23 {
			err = r.Scan(&v.ID, &v.PolicyID, &v.State, &v.Kind, &v.ArchiveTargetID, &v.FinishedAt, &v.FailureStage, &v.FailureClass, &v.Abandoned, &v.Stats.StartedAt, &v.Stats.EndedAt, &v.Stats.TotalBytes, &v.Stats.AddedBytes, &v.Stats.Files)
		} else if s.schema >= 19 {
			err = r.Scan(&v.ID, &v.PolicyID, &v.State, &v.Kind, &v.ArchiveTargetID, &v.FinishedAt, &v.FailureStage, &v.FailureClass, &v.Abandoned)
		} else {
			err = r.Scan(&v.ID, &v.PolicyID, &v.State, &v.Kind, &v.ArchiveTargetID, &v.FinishedAt)
		}
		if err != nil {
			return err
		}
		result.Jobs = append(result.Jobs, v)
		return nil
	}); err != nil {
		return Snapshot{}, errors.New("read job state")
	}
	if err = tx.Commit(); err != nil {
		return Snapshot{}, errors.New("state snapshot not confirmed")
	}
	return result, nil
}

func syncDirectory(path string) error {
	return privatefs.SyncDirectory(path)
}
