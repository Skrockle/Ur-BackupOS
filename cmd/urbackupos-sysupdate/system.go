//go:build linux

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"ur-backupos/internal/slotswitch/stateglue"
	"ur-backupos/internal/state"
	"ur-backupos/internal/sysupdate"
)

const (
	systemctl  = "/usr/bin/systemctl"
	serverUser = "urbackupos"
	stateDir   = "/srv/ubos/server/state"
)

func snapshots() stateglue.Snapshots {
	return stateglue.Snapshots{StateDir: stateDir, Dir: filepath.Join(sysupdate.Directory, "snapshots")}
}

func command(ctx context.Context, name string, args ...string) (string, error) {
	return execute(exec.CommandContext(ctx, name, args...))
}

func execute(cmd *exec.Cmd) (string, error) {
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin", "LC_ALL=C"}
	cmd.Dir = "/"
	cmd.WaitDelay = 5 * time.Second
	var out, problem bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &problem
	err := cmd.Run()
	if err != nil {
		err = fmt.Errorf("%s: %w: %.300s", filepath.Base(cmd.Path), err, problem.String())
	}
	return out.String(), err
}

// asServer runs this program again as the server user.
func asServer(ctx context.Context, args ...string) (string, error) {
	u, err := user.Lookup(serverUser)
	if err != nil {
		return "", err
	}
	uid, err1 := strconv.ParseUint(u.Uid, 10, 32)
	gid, err2 := strconv.ParseUint(u.Gid, 10, 32)
	if err1 != nil || err2 != nil || uid == 0 {
		return "", errors.New("server user is unusable")
	}
	self, err := os.Executable()
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, self, append([]string{"state"}, args...)...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid)}}
	return execute(cmd)
}

func stateCommand(ctx context.Context, args []string, out io.Writer) error {
	if os.Geteuid() == 0 {
		return errors.New("state is only touched as its owner")
	}
	syscall.Umask(0o077)
	s := snapshots()
	ref := ""
	if len(args) == 2 {
		ref = args[1]
	}
	switch {
	case args[0] == "close" && len(args) == 1:
		return state.CloseIntake(stateDir)
	case args[0] == "open" && len(args) == 1:
		return state.OpenIntake(stateDir)
	case args[0] == "idle" && len(args) == 1:
		store, err := state.Open(ctx, stateDir)
		if err != nil {
			return err
		}
		idle, err := store.Drained(ctx, time.Now())
		if err = errors.Join(err, store.Close()); err == nil && !idle {
			err = errors.New("executions still run")
		}
		return err
	case args[0] == "backup" && len(args) == 1:
		// Only the newest attempt can still need its snapshot.
		if err := os.RemoveAll(s.Dir); err != nil {
			return err
		}
		if err := os.Mkdir(s.Dir, 0o700); err != nil {
			return err
		}
		ref, err := s.Backup(ctx)
		if err == nil {
			_, err = fmt.Fprintln(out, ref)
		}
		return err
	case args[0] == "verify" && len(args) == 2:
		return s.Verify(ctx, ref)
	case args[0] == "restore" && len(args) == 2:
		return s.Restore(ctx, ref)
	case args[0] == "migrate" && len(args) == 1:
		store, err := state.Open(ctx, stateDir)
		if err == nil {
			return store.Close() // already current
		}
		to := filepath.Join(s.Dir, "migration")
		if err = os.RemoveAll(to); err != nil {
			return err
		}
		return state.Migrate(ctx, stateDir, to)
	}
	return errors.New("unknown state command")
}

func sum(data []byte) string {
	s := sha256.Sum256(data)
	return hex.EncodeToString(s[:])
}

// replace writes a root-owned file completely or not at all.
func replace(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".new-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	_, err = f.Write(data)
	if err = errors.Join(err, f.Sync()); err != nil {
		return err
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return err
	}
	// FAT keeps the size in the directory entry. A rename makes a new entry with
	// size 0, and only another sync of the file fills it in: without it a power
	// cut leaves an empty file on the EFI partition.
	if err = f.Sync(); err != nil {
		return err
	}
	return syncDir(filepath.Dir(path))
}

func remove(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return syncDir(filepath.Dir(path))
}

func syncDir(path string) error {
	d, err := os.Open(path)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
