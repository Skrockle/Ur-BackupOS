package state

import (
	"context"
	"database/sql/driver"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"modernc.org/sqlite"
)

// Backup creates a standalone verified SQLite copy in a new private directory.
// A returned error must never be interpreted as successful publication.
func (s *Store) Backup(ctx context.Context, destination string) error {
	return s.backup(ctx, destination, maxDatabasePages)
}

func (s *Store) backup(ctx context.Context, destination string, maxPages int) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return err
	}
	destination, err := canonicalDestination(destination)
	if err != nil {
		return err
	}
	if err := s.acquire(ctx); err != nil {
		return err
	}
	// The copy reads one moment over its own connection, so that jobs and
	// computers go on meanwhile. Close waits for it.
	schema := s.schema
	s.copies.Add(1)
	s.release()
	defer s.copies.Done()
	if err := os.Mkdir(destination, 0700); err != nil {
		return errors.New("backup destination must be new")
	}
	stage := filepath.Join(destination, "state.db.partial")
	f, err := os.OpenFile(stage, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return errors.New("create private backup stage")
	}
	if err = f.Close(); err != nil {
		return errors.New("close private backup stage")
	}
	// Only this invocation's explicitly named staging files may be removed.
	defer func() {
		for _, suffix := range []string{"", "-journal", "-wal", "-shm"} {
			_ = os.Remove(stage + suffix)
		}
	}()
	u := url.URL{Scheme: "file", Path: stage}
	q := url.Values{}
	q.Set("mode", "rw")
	q.Add("_pragma", "synchronous(FULL)")
	q.Add("_pragma", "journal_mode(DELETE)")
	q.Add("_pragma", pageLimitPragma(maxPages))
	u.RawQuery = q.Encode()
	if err = copyOnline(ctx, filepath.Join(s.directory, "state.db"), u.String(), s.copying); err != nil {
		return errors.New("native online backup not confirmed")
	}
	check, err := connect(stage, true)
	if err != nil {
		return errors.New("open backup for verification")
	}
	err = validateVersion(ctx, check, schema)
	closeErr := check.Close()
	if err != nil || closeErr != nil {
		return errors.New("backup verification failed")
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	f, err = os.OpenFile(stage, os.O_RDWR, 0)
	if err != nil {
		return errors.New("open backup for flush")
	}
	err = f.Sync()
	closeErr = f.Close()
	if err != nil || closeErr != nil {
		return errors.New("backup file flush not confirmed")
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = os.Rename(stage, filepath.Join(destination, "state.db")); err != nil {
		return errors.New("publish backup failed")
	}
	if err = syncDirectory(destination); err != nil {
		return err
	}
	return syncDirectory(filepath.Dir(destination))
}

func copyOnline(ctx context.Context, path, uri string, before func()) (result error) {
	db, err := connect(path, true)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, db.Close()) }()
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, conn.Close()) }()
	// The open read keeps the copied moment: without it every write in between
	// would start the copy over.
	if _, err = conn.ExecContext(ctx, "BEGIN"); err != nil {
		return err
	}
	defer func() {
		_, err := conn.ExecContext(context.WithoutCancel(ctx), "ROLLBACK")
		result = errors.Join(result, err)
	}()
	var tables int
	if err = conn.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema").Scan(&tables); err != nil {
		return err
	}
	return conn.Raw(func(raw any) error {
		capability, ok := raw.(interface {
			NewBackup(string) (*sqlite.Backup, error)
		})
		if !ok {
			return errors.New("native backup API unavailable")
		}
		backup, err := capability.NewBackup(uri)
		if err != nil {
			return err
		}
		return runBackup(ctx, backup, before)
	})
}

type nativeBackup interface {
	Step(int32) (bool, error)
	Commit() (driver.Conn, error)
	Finish() error
}

func runBackup(ctx context.Context, backup nativeBackup, before func()) (result error) {
	active := true
	defer func() {
		if active {
			result = errors.Join(result, backup.Finish())
		}
	}()
	for steps := 0; steps < maxDatabasePages/16+1; steps++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		if before != nil {
			before()
		}
		more, err := backup.Step(16)
		if err != nil {
			return err
		}
		if !more {
			// Expose the destination connection to check its close error too.
			destination, err := backup.Commit()
			active = false
			if err != nil {
				return err
			}
			return destination.Close()
		}
	}
	return errors.New("backup page work limit exceeded")
}
