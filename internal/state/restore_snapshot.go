package state

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"ur-backupos/internal/privatefs"
)

// RestoreSnapshot puts a verified Backup copy (state.db of schema `schema`)
// back in place of the current database, for a rollback after an update whose
// new version already migrated or wrote the state. It takes the exclusive
// state lock, so a running controller refuses it; the caller keeps job intake
// closed. The replaced database and its WAL/SHM files are kept next to it as
// state.db.replaced-<n>[-wal|-shm] for diagnosis, never reused: a stale WAL of
// the newer database must not be applied to the older file.
//
// The operation is resumable: a crash between the two renames leaves
// state.db.restore, which the next call completes before anything else.
func RestoreSnapshot(ctx context.Context, dir, backup string, schema int) (result error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	if schema < 1 || schema > schemaVersion {
		return errors.New("unsupported snapshot schema")
	}
	canonical, err := canonicalDestination(dir)
	if err != nil {
		return err
	}
	source, err := canonicalDestination(backup)
	if err != nil {
		return err
	}
	if source == canonical || strings.HasPrefix(source, canonical+string(filepath.Separator)) {
		return errors.New("snapshot must be outside the state directory")
	}
	info, err := os.Lstat(canonical)
	if err != nil || !info.IsDir() || !privateOwned(info) {
		return errors.New("state directory must be private and owned")
	}
	root, err := os.OpenRoot(canonical)
	if err != nil {
		return errors.New("open state directory")
	}
	defer root.Close()
	lock, err := lockState(root)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, lock.Close()) }()

	data, err := privatefs.ReadPrivate(filepath.Join(source, "state.db"), maxDatabaseBytes)
	if err != nil {
		return errors.New("read snapshot")
	}
	// Verify the snapshot itself, read-only, before touching the live database.
	check, err := connect(filepath.Join(source, "state.db"), true)
	if err != nil {
		return errors.New("open snapshot for verification")
	}
	verr := validateVersion(ctx, check, schema)
	cerr := check.Close()
	if verr != nil || cerr != nil {
		return errors.New("snapshot schema or integrity rejected")
	}

	// Finish an interrupted earlier restore first.
	_, restoreErr := root.Lstat("state.db.restore")
	_, liveErr := root.Lstat("state.db")
	switch {
	case restoreErr == nil && os.IsNotExist(liveErr) && stagedMatches(root, data):
		return finishRestore(ctx, root, canonical, schema)
	case restoreErr == nil:
		// Staged file of another snapshot (or the live database still there):
		// never trust it, stage this snapshot afresh.
		if err = root.Remove("state.db.restore"); err != nil {
			return errors.New("remove stale restore file")
		}
	case !os.IsNotExist(restoreErr):
		return errors.New("inspect restore file")
	}

	staged, err := root.OpenFile("state.db.restore", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return errors.New("create restore file")
	}
	_, werr := staged.Write(data)
	if werr == nil {
		werr = staged.Sync()
	}
	if cerr = staged.Close(); werr != nil || cerr != nil {
		_ = root.Remove("state.db.restore")
		return errors.New("write restore file")
	}
	if err = syncDirectory(canonical); err != nil {
		return err
	}
	n := strconv.FormatInt(time.Now().UnixNano(), 10)
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if _, e := root.Lstat("state.db" + suffix); e == nil {
			if err = root.Rename("state.db"+suffix, "state.db.replaced-"+n+suffix); err != nil {
				return errors.New("set aside current state")
			}
		}
	}
	if err = syncDirectory(canonical); err != nil {
		return err
	}
	return finishRestore(ctx, root, canonical, schema)
}

func stagedMatches(root *os.Root, want []byte) bool {
	f, err := root.Open("state.db.restore")
	if err != nil {
		return false
	}
	defer f.Close()
	got, err := io.ReadAll(io.LimitReader(f, int64(len(want))+1))
	return err == nil && bytes.Equal(got, want)
}

func finishRestore(ctx context.Context, root *os.Root, dir string, schema int) error {
	// A WAL/SHM of the replaced database (a crash can leave them behind) must never
	// be applied to the restored file: set them aside before the new file appears.
	n := strconv.FormatInt(time.Now().UnixNano(), 10)
	for _, suffix := range []string{"-wal", "-shm"} {
		if _, e := root.Lstat("state.db" + suffix); e == nil {
			if err := root.Rename("state.db"+suffix, "state.db.replaced-"+n+suffix); err != nil {
				return errors.New("set aside stale write-ahead log")
			}
		}
	}
	if err := syncDirectory(dir); err != nil {
		return err
	}
	if err := root.Rename("state.db.restore", "state.db"); err != nil {
		return errors.New("put restored state in place")
	}
	if err := syncDirectory(dir); err != nil {
		return err
	}
	db, err := connect(filepath.Join(dir, "state.db"), true)
	if err != nil {
		return errors.New("open restored state")
	}
	verr := validateVersion(ctx, db, schema)
	cerr := db.Close()
	if verr != nil || cerr != nil {
		return errors.New("restored state rejected")
	}
	return nil
}
