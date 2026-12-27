//go:build linux

package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/configbackup"
	"ur-backupos/internal/rustfsiam"
	"ur-backupos/internal/spool"
	"ur-backupos/internal/strictjson"
)

// memoryPool is the bucket in the pool.
type memoryPool struct {
	files         map[string][]byte
	bucket        bool
	missing, down bool
}

func (m *memoryPool) Create(context.Context) error {
	if m.missing {
		return errors.New("a disk is missing")
	}
	m.bucket = true
	return nil
}

func (m *memoryPool) List(context.Context) (out []rustfsiam.Object, err error) {
	if m.down {
		return nil, errors.New("connection refused")
	}
	if !m.bucket {
		return nil, rustfsiam.ErrNoBucket
	}
	for k, v := range m.files {
		out = append(out, rustfsiam.Object{Key: k, Size: int64(len(v))})
	}
	slices.SortFunc(out, func(a, b rustfsiam.Object) int { return strings.Compare(a.Key, b.Key) })
	return out, nil
}

func (m *memoryPool) Put(_ context.Context, key string, body io.Reader, _ int64, _ string) (err error) {
	m.files[key], err = io.ReadAll(body)
	return err
}

func (m *memoryPool) Get(_ context.Context, key string, w io.Writer, _ int64) error {
	if m.down || m.files[key] == nil {
		return errors.New("not there")
	}
	_, err := w.Write(m.files[key])
	return err
}

func (m *memoryPool) Delete(_ context.Context, key string) error {
	delete(m.files, key)
	return nil
}

// copyLab is a device with a pool that copies its own configuration.
func copyLab(t *testing.T) (*restoreLab, *memoryPool, func(string) configbackup.CopyStatus) {
	t.Helper()
	l, pool := newRestoreLab(t), &memoryPool{files: map[string][]byte{}}
	before := openPool
	t.Cleanup(func() { openPool = before })
	openPool = func(string) (poolStore, error) { return pool, nil }
	recipient, err := os.ReadFile(filepath.Join(filepath.Dir(l.root), "source/rescue/recipient.txt"))
	if err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{"rescue/recipient.txt": string(recipient), "rescue/ubos-pool-bundle-20261227-090000.age": "bundle", "pool/pool.json": "{}", "keys/ubos-s0.key": "k", "rustfs/credentials.env": oldCredentials, "rustfs-ca.pem": "ca", "server/vault-key/identity.txt": "v"} {
		write(t, filepath.Join(l.root, name), content)
	}
	return l, pool, func(action string) configbackup.CopyStatus {
		t.Helper()
		l.now = l.now.Add(time.Second)
		if action == configbackup.ActionMake {
			write(t, filepath.Join(l.dir, configbackup.CopySnapshot, "state.db"), "state")
		}
		if err := spool.Write(filepath.Join(l.spool, configbackup.CopyRequestFile), configbackup.CopyRequest{Action: action, At: l.now, KeepOut: l.keepOut}, 0o600); err != nil {
			t.Fatal(err)
		}
		var log bytes.Buffer
		code := l.runCopy(func() time.Time { return l.now }, &log)
		data, err := os.ReadFile(filepath.Join(l.dir, configbackup.CopyStatusFile))
		var st configbackup.CopyStatus
		if err != nil || strictjson.Decode(data, &st) != nil || !st.Asked.Equal(l.now) || (code == 0) != (st.State == configbackup.Done) {
			t.Fatalf("%d %v %s %s", code, err, data, log.String())
		}
		if _, err = os.Lstat(filepath.Join(l.dir, configbackup.CopySnapshot)); err == nil {
			t.Fatal("snapshot left behind")
		}
		return st
	}
}

func TestCopiesOnDeviceAndInPool(t *testing.T) {
	l, pool, ask := copyLab(t)
	st := ask(configbackup.ActionList)
	if len(st.Local)+len(st.Pool) != 0 || pool.bucket {
		t.Fatalf("%+v", st)
	}
	st = ask(configbackup.ActionMake)
	if len(st.Local) != 1 || !slices.Equal(st.Local, st.Pool) || st.PoolReason != "" {
		t.Fatalf("%+v", st)
	}
	m, err := configbackup.Extract(bytes.NewReader(pool.files[st.Pool[0].Name]), l.key, filepath.Join(t.TempDir(), "x"))
	if err != nil || !m.Info.Copy || !m.Pool || slices.ContainsFunc(m.Files, func(f configbackup.File) bool { return strings.HasPrefix(f.Path, "rescue/ubos-") }) {
		t.Fatalf("%+v %v", m, err)
	}
	for range 14 {
		st = ask(configbackup.ActionMake)
	}
	if len(st.Local) != 10 || len(st.Pool) != 10 || st.Local[9].Name != configbackup.CopyName(l.now) {
		t.Fatalf("%+v", st)
	}
	// Foreign files in the bucket stay.
	pool.files["note.txt"] = []byte("x")
	ask(configbackup.ActionMake)
	if pool.files["note.txt"] == nil {
		t.Fatal("foreign file removed")
	}
	// A clock that was set back does not cost the new copy.
	l.now = l.now.Add(-48 * time.Hour)
	st = ask(configbackup.ActionMake)
	if !slices.ContainsFunc(st.Local, func(c configbackup.Copy) bool { return c.Name == configbackup.CopyName(l.now) }) {
		t.Fatalf("%+v", st)
	}
}

func TestCopyWaitsForThePool(t *testing.T) {
	_, pool, ask := copyLab(t)
	pool.missing = true
	if st := ask(configbackup.ActionMake); len(st.Local) != 1 || len(st.Pool) != 0 || st.PoolReason != "disk" {
		t.Fatalf("%+v", st)
	}
	pool.missing, pool.down = false, true
	if st := ask(configbackup.ActionPush); st.PoolReason != "unreachable" {
		t.Fatalf("%+v", st)
	}
	pool.down = false
	st := ask(configbackup.ActionPush)
	if len(st.Local) != 1 || !slices.Equal(st.Local, st.Pool) || st.PoolReason != "" {
		t.Fatalf("%+v", st)
	}
	openPool = func(string) (poolStore, error) { return nil, errNoPool }
	if st = ask(configbackup.ActionMake); len(st.Local) != 2 || st.PoolReason != "none" {
		t.Fatalf("%+v", st)
	}
}

func TestCopyLeavesTheLastSpaceToBackups(t *testing.T) {
	l, pool, ask := copyLab(t)
	l.keepOut = true
	if st := ask(configbackup.ActionMake); len(st.Local) != 1 || len(st.Pool) != 0 || st.PoolReason != "full" || pool.bucket {
		t.Fatalf("%+v", st)
	}
	l.keepOut = false
	if st := ask(configbackup.ActionPush); len(st.Pool) != 1 {
		t.Fatalf("%+v", st)
	}
}

func TestCopyLeavesNothingOutside(t *testing.T) {
	l, _, ask := copyLab(t)
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(l.dir, configbackup.CopyDirectory)); err != nil {
		t.Fatal(err)
	}
	if st := ask(configbackup.ActionMake); st.State != configbackup.Failed {
		t.Fatalf("%+v", st)
	}
	if left, _ := os.ReadDir(outside); len(left) != 0 {
		t.Fatal(left)
	}
	if st := ask("remove"); st.Reason != "request" {
		t.Fatalf("%+v", st)
	}
}

func TestCopyIsPutBack(t *testing.T) {
	for _, place := range []string{"device", "pool"} {
		l, pool, ask := copyLab(t)
		name := ask(configbackup.ActionMake).Local[0].Name
		if place == "pool" {
			if err := os.RemoveAll(filepath.Join(l.dir, configbackup.CopyDirectory)); err != nil {
				t.Fatal(err)
			}
		}
		l.copy = name
		st := l.ask(configbackup.ActionCheck, "")
		if st.State != configbackup.Done || !st.Summary.KeepPool || !st.Summary.Info.Copy {
			t.Fatalf("%s %+v", place, st)
		}
		pool.down = true
		for _, bad := range []string{"20200101T000000Z.age", "../server/server.json"} {
			l.copy = bad
			if st = l.ask(configbackup.ActionCheck, ""); st.State != configbackup.Failed || st.Reason != "copy" && st.Reason != "request" {
				t.Fatalf("%s %+v", bad, st)
			}
		}
	}
}

// Without its pool a device would lose the rescue bundle by a copy.
func TestCopyNeedsItsPool(t *testing.T) {
	l, _, ask := copyLab(t)
	l.copy = ask(configbackup.ActionMake).Local[0].Name
	if err := os.RemoveAll(filepath.Join(l.root, "pool")); err != nil {
		t.Fatal(err)
	}
	if st := l.ask(configbackup.ActionCheck, ""); st.Reason != "nopool" {
		t.Fatalf("%+v", st)
	}
}
