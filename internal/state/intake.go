package state

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"time"
)

// The intake gate is a private marker file in the state directory. It works
// without the state lock, so an updater can close intake while the controller
// runs: ClaimNext then hands out no new execution. Executions already claimed
// keep running (see ActiveExecutions for draining). A marker that cannot be
// read as a private regular file counts as closed.
const intakeMarker = "intake.closed"

func openStateRoot(dir string) (*os.Root, string, error) {
	canonical, err := canonicalDestination(dir)
	if err != nil {
		return nil, "", err
	}
	info, err := os.Lstat(canonical)
	if err != nil || !info.IsDir() || !privateOwned(info) {
		return nil, "", errors.New("state directory must be private and owned")
	}
	root, err := os.OpenRoot(canonical)
	if err != nil {
		return nil, "", errors.New("open state directory")
	}
	return root, canonical, nil
}

// CloseIntake durably closes job intake; closing twice is fine.
func CloseIntake(dir string) error {
	root, canonical, err := openStateRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	f, err := root.OpenFile(intakeMarker, os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return errors.New("create intake marker")
	}
	syncErr := f.Sync()
	if closeErr := f.Close(); syncErr != nil || closeErr != nil {
		return errors.New("flush intake marker")
	}
	return syncDirectory(canonical)
}

// OpenIntake removes the marker; opening twice is fine.
func OpenIntake(dir string) error {
	root, canonical, err := openStateRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	if err = root.Remove(intakeMarker); err != nil && !os.IsNotExist(err) {
		return errors.New("remove intake marker")
	}
	return syncDirectory(canonical)
}

// IntakeClosed reports whether the marker exists. An unreadable or foreign
// marker is an error, which callers must treat as closed.
func IntakeClosed(dir string) (bool, error) {
	root, _, err := openStateRoot(dir)
	if err != nil {
		return true, err
	}
	defer root.Close()
	info, err := root.Lstat(intakeMarker)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil || !info.Mode().IsRegular() || !privateOwned(info) {
		return true, errors.New("intake marker rejected")
	}
	return true, nil
}

// ActiveExecutions counts claimed executions, for draining before an update.
func (s *Store) ActiveExecutions(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM job_runs WHERE state IN ('running','reconciling') AND claim_token!=''").Scan(&n)
	return n, err
}

// PauseIntake stops handing out executions for the rest of this process. The
// marker file above belongs to the updater and survives a crash; this does not.
func (s *Store) PauseIntake() { s.paused.Store(true) }

// HoldIntake stops handing out executions until ReleaseIntake. It is separate
// from PauseIntake, so releasing it never undoes a pending plan takeover.
func (s *Store) HoldIntake()      { s.held.Store(true) }
func (s *Store) ReleaseIntake()   { s.held.Store(false) }
func (s *Store) IntakeHeld() bool { return s.held.Load() }

// Drained reports whether no execution holds a valid lease. An expired lease
// belongs to nobody any more; it must not keep the system from going down.
func (s *Store) Drained(ctx context.Context, now time.Time) (bool, error) {
	n := 0
	err := s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, "SELECT count(*) FROM job_runs WHERE state IN ('running','reconciling') AND claim_token!='' AND lease_until>?", now.UnixNano()).Scan(&n)
	})
	return err == nil && n == 0, err
}

// Idle reports whether no execution is claimed. It runs as a transaction of
// its own, so a claim that passed the gate just before PauseIntake is counted.
func (s *Store) Idle(ctx context.Context) (bool, error) {
	n := 0
	err := s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, "SELECT count(*) FROM job_runs WHERE state IN ('running','reconciling') AND claim_token!=''").Scan(&n)
	})
	return err == nil && n == 0, err
}

// ErrNewerSchema: the copy was written by a newer version.
var ErrNewerSchema = errors.New("snapshot schema is newer than this program")

// VerifySnapshot checks a Backup copy read-only and returns its schema version.
func VerifySnapshot(ctx context.Context, dir string) (int, error) {
	source, err := canonicalDestination(dir)
	if err != nil {
		return 0, err
	}
	db, err := connect(filepath.Join(source, "state.db"), true)
	if err != nil {
		return 0, errors.New("open snapshot")
	}
	defer db.Close()
	var version int
	if err = db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil || version < 1 {
		return 0, errors.New("snapshot schema rejected")
	}
	if version > schemaVersion {
		return 0, ErrNewerSchema
	}
	if err = validateVersion(ctx, db, version); err != nil {
		return 0, errors.New("snapshot schema or integrity rejected")
	}
	return version, nil
}
