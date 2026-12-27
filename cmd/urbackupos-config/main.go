//go:build linux

// urbackupos-config is the narrow root helper that writes the configuration
// backup and puts one back (docs/architecture/2026-12-27-config-backup.md). Only root can read
// the disk keys; the server gets nothing but the encrypted file.
//
//	urbackupos-config handle    one request of the server for a backup
//	urbackupos-config restore   one request of the server to put one back
//	urbackupos-config settle    at boot, before anything uses the state
package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"ur-backupos/internal/configbackup"
	"ur-backupos/internal/identifiers"
	"ur-backupos/internal/spool"
	"ur-backupos/internal/strictjson"
	"ur-backupos/internal/sysupdate"
)

const requestAge = 5 * time.Minute

type layout struct{ root, dir, spool, share string }

func main() {
	os.Exit(run(os.Args[1:], layout{"/srv/ubos", configbackup.Directory, configbackup.Spool, "/usr/share/urbackupos"}, func() time.Time { return time.Now().UTC() }, os.Stderr))
}

func run(args []string, l layout, clock func() time.Time, stderr io.Writer) int {
	if len(args) == 1 && (args[0] == "restore" || args[0] == "settle") {
		return runRestore(args[0], l, clock, stderr)
	}
	if len(args) == 1 && args[0] == "copy" {
		return l.runCopy(clock, stderr)
	}
	if len(args) != 1 || args[0] != "handle" {
		fmt.Fprintln(stderr, "usage: urbackupos-config handle|copy|restore|settle")
		return 2
	}
	st := configbackup.Status{State: configbackup.Failed, Reason: "request"}
	err := l.handle(&st, clock)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
	}
	st.At = clock()
	// The copy of the state is of no use to anyone afterwards.
	_ = os.RemoveAll(filepath.Join(l.dir, configbackup.SnapshotName))
	if spool.Write(filepath.Join(l.dir, configbackup.StatusFile), st, 0o644) != nil {
		fmt.Fprintln(stderr, "error: status not written")
		return 1
	}
	if err != nil {
		return 1
	}
	return 0
}

func runRestore(step string, l layout, clock func() time.Time, stderr io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	r, err := appliance(l, clock, stderr)
	if err == nil && step == "settle" {
		err = r.settle()
	} else if err == nil {
		err = r.handle(ctx)
	}
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	return 0
}

func (l layout) handle(st *configbackup.Status, clock func() time.Time) error {
	var req configbackup.Request
	data, err := spool.Read(filepath.Join(l.spool, configbackup.RequestFile), 4<<10)
	if err != nil || strictjson.Decode(data, &req) != nil || !identifiers.Valid(req.Actor) {
		return errors.New("invalid request")
	}
	now := clock()
	st.Actor, st.Asked = req.Actor, req.At
	if req.At.After(now.Add(time.Minute)) || req.At.Before(now.Add(-requestAge)) {
		return errors.New("request is too old")
	}
	st.State, st.At = configbackup.Working, now
	if err = spool.Write(filepath.Join(l.dir, configbackup.StatusFile), *st, 0o644); err != nil {
		return err
	}
	st.State = configbackup.Failed
	// Only the copy that root made at the first start decides who can read.
	st.Reason = "recipient"
	recipient, err := l.recipient()
	if err != nil {
		return err
	}
	st.Reason = "content"
	info, err := l.info(now)
	if err != nil {
		return err
	}
	size, sum, err := l.write(recipient, info)
	if errors.Is(err, syscall.ENOSPC) {
		st.Reason = "space"
	}
	if err != nil {
		return err
	}
	*st = configbackup.Status{State: configbackup.Done, Actor: req.Actor, Asked: req.At, Size: size, SHA256: sum}
	return nil
}

func (l layout) recipient() (string, error) {
	recipient, err := spool.Read(filepath.Join(l.root, "rescue/recipient.txt"), 1<<10)
	if err != nil {
		return "", errors.New("recovery key unknown")
	}
	return strings.TrimSpace(string(recipient)), nil
}

func (l layout) info(now time.Time) (configbackup.Info, error) {
	info := configbackup.Info{Created: now.Truncate(time.Second)}
	if system, err := sysupdate.ReadSystem(l.share); err == nil {
		info.Version = system.Name
	}
	var err error
	info.Name, err = os.Hostname()
	return info, err
}

// write puts the finished file in place in one step. The directory belongs to
// the server, so the name is new and random and no link is followed.
func (l layout) write(recipient string, info configbackup.Info) (int64, string, error) {
	place := filepath.Join(l.dir, configbackup.PackageFile)
	old, _ := filepath.Glob(place + ".*")
	for _, name := range append(old, place) {
		if err := os.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
			return 0, "", err
		}
	}
	tmp := place + "." + rand.Text()
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o644)
	if err != nil {
		return 0, "", err
	}
	defer os.Remove(tmp)
	sum := sha256.New()
	_, err = configbackup.Create(io.MultiWriter(f, sum), recipient, l.root, filepath.Join(l.dir, configbackup.SnapshotName), info)
	if err == nil {
		err = f.Chmod(0o644)
	}
	if err == nil {
		err = f.Sync()
	}
	done, statErr := f.Stat()
	if err = errors.Join(err, statErr, f.Close()); err != nil {
		return 0, "", err
	}
	if err = os.Rename(tmp, place); err != nil {
		return 0, "", err
	}
	return done.Size(), hex.EncodeToString(sum.Sum(nil)), nil
}
