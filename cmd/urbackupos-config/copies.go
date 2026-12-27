//go:build linux

package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"ur-backupos/internal/configbackup"
	"ur-backupos/internal/rustfsiam"
	"ur-backupos/internal/spool"
	"ur-backupos/internal/strictjson"
)

// poolTime limits one visit to the storage service.
const poolTime = 3 * time.Minute

// poolStore is the bucket for copies in the pool of this device.
type poolStore interface {
	Create(context.Context) error
	List(context.Context) ([]rustfsiam.Object, error)
	Put(ctx context.Context, key string, body io.Reader, size int64, sum string) error
	Get(ctx context.Context, key string, w io.Writer, limit int64) error
	Delete(ctx context.Context, key string) error
}

var errNoPool = errors.New("this device has no pool")

// openPool uses the maintenance key, which only root can read.
var openPool = func(root string) (poolStore, error) {
	if _, err := os.Lstat(filepath.Join(root, "pool/pool.json")); errors.Is(err, fs.ErrNotExist) {
		return nil, errNoPool
	}
	access, secret, err := rustfsiam.ReadKeyFile(filepath.Join(root, "rustfs/maintenance.key"))
	if err != nil {
		return nil, err
	}
	defer clear(access)
	defer clear(secret)
	admin, err := rustfsiam.NewAdmin("https://127.0.0.1:9120", filepath.Join(root, "rustfs-ca.pem"), access, secret, nil)
	if err != nil {
		return nil, err
	}
	return admin.Objects(configbackup.PoolBucket)
}

func (l layout) runCopy(clock func() time.Time, stderr io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	st := configbackup.CopyStatus{State: configbackup.Failed, Reason: "request", Local: []configbackup.Copy{}, Pool: []configbackup.Copy{}}
	err := l.copies(ctx, &st, clock, stderr)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
	}
	st.At = clock()
	_ = os.RemoveAll(filepath.Join(l.dir, configbackup.CopySnapshot))
	if e := spool.Write(filepath.Join(l.dir, configbackup.CopyStatusFile), st, 0o644); e != nil {
		fmt.Fprintln(stderr, "error: status not written")
		return 1
	}
	if err != nil {
		return 1
	}
	return 0
}

func (l layout) copies(ctx context.Context, st *configbackup.CopyStatus, clock func() time.Time, log io.Writer) error {
	var req configbackup.CopyRequest
	data, err := spool.Read(filepath.Join(l.spool, configbackup.CopyRequestFile), 4<<10)
	if err != nil || strictjson.Decode(data, &req) != nil {
		return errors.New("invalid request")
	}
	now := clock()
	st.Action, st.Asked = req.Action, req.At
	if req.At.After(now.Add(time.Minute)) || req.At.Before(now.Add(-requestAge)) {
		return errors.New("request is too old")
	}
	// The directory belongs to the server; nothing in it leads outside.
	dir, err := os.OpenRoot(l.dir)
	if err != nil {
		return err
	}
	defer dir.Close()
	made := ""
	switch req.Action {
	case configbackup.ActionMake:
		made, err = l.makeCopy(dir, st, now)
	case configbackup.ActionPush, configbackup.ActionList:
	default:
		return errors.New("invalid request")
	}
	// What is there is shown even if the new copy failed.
	st.Local = localCopies(dir)
	if err != nil {
		if errors.Is(err, syscall.ENOSPC) {
			st.Reason = "space"
		}
		return err
	}
	if made != "" {
		for _, name := range configbackup.Surplus(st.Local, false) {
			if name != made {
				_ = dir.Remove(filepath.Join(configbackup.CopyDirectory, name))
			}
		}
		st.Local = localCopies(dir)
	}
	st.State, st.Reason = configbackup.Done, ""
	ctx, cancel := context.WithTimeout(ctx, poolTime)
	defer cancel()
	if err = l.toPool(ctx, st, dir, req.Action != configbackup.ActionList, req.KeepOut); err != nil {
		if errors.Is(err, errNoPool) {
			st.PoolReason = "none"
			return nil
		}
		// A copy on the device alone is still a copy; the page says the rest.
		fmt.Fprintln(log, "pool:", err)
		if st.PoolReason == "" {
			st.PoolReason = "unreachable"
		}
	}
	return nil
}

func (l layout) makeCopy(dir *os.Root, st *configbackup.CopyStatus, now time.Time) (string, error) {
	st.Reason = "recipient"
	recipient, err := l.recipient()
	if err != nil {
		return "", err
	}
	st.Reason = "content"
	info, err := l.info(now)
	if err != nil {
		return "", err
	}
	info.Copy = true
	if err = dir.Mkdir(configbackup.CopyDirectory, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
		return "", err
	}
	name := filepath.Join(configbackup.CopyDirectory, configbackup.CopyName(now))
	if _, err = dir.Lstat(name); err == nil {
		return "", errors.New("a copy of this second exists")
	}
	if old, err := fs.Glob(dir.FS(), configbackup.CopyDirectory+"/new.*"); err == nil {
		for _, name := range old {
			_ = dir.Remove(name)
		}
	}
	tmp := filepath.Join(configbackup.CopyDirectory, "new."+rand.Text())
	f, err := dir.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return "", err
	}
	defer dir.Remove(tmp)
	_, err = configbackup.Create(f, recipient, l.root, filepath.Join(l.dir, configbackup.CopySnapshot), info)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return "", err
	}
	return filepath.Base(name), dir.Rename(tmp, name)
}

func localCopies(dir *os.Root) []configbackup.Copy {
	out := []configbackup.Copy{}
	entries, _ := fs.ReadDir(dir.FS(), configbackup.CopyDirectory)
	for _, e := range entries {
		info, err := e.Info()
		if _, ok := configbackup.CopyTime(e.Name()); ok && err == nil && info.Mode().IsRegular() {
			out = append(out, configbackup.Copy{Name: e.Name(), Size: info.Size()})
		}
	}
	return out
}

func poolCopies(ctx context.Context, pool poolStore) ([]configbackup.Copy, error) {
	objects, err := pool.List(ctx)
	if err != nil {
		return nil, err
	}
	out := []configbackup.Copy{}
	for _, o := range objects {
		if _, ok := configbackup.CopyTime(o.Key); ok {
			out = append(out, configbackup.Copy{Name: o.Key, Size: o.Size})
		}
	}
	return out, nil
}

// toPool brings the newest copy of this device to the pool.
func (l layout) toPool(ctx context.Context, st *configbackup.CopyStatus, dir *os.Root, change, keepOut bool) error {
	pool, err := openPool(l.root)
	if err != nil {
		return err
	}
	there, err := poolCopies(ctx, pool)
	if err == nil {
		st.Pool = there
	}
	if errors.Is(err, rustfsiam.ErrNoBucket) {
		err = nil
		if change && !keepOut && len(st.Local) != 0 {
			if err = pool.Create(ctx); err != nil {
				st.PoolReason = "disk"
			}
		}
	}
	if err != nil || !change || len(st.Local) == 0 {
		return err
	}
	newest := st.Local[len(st.Local)-1]
	for _, c := range st.Pool {
		if c == newest {
			return nil
		}
	}
	if keepOut {
		st.PoolReason = "full"
		return errors.New("the pool is nearly full")
	}
	if err = put(ctx, pool, dir, newest); err != nil {
		return err
	}
	st.Pool = append(st.Pool, newest)
	for _, name := range configbackup.Surplus(st.Pool, true) {
		if name != newest.Name {
			err = errors.Join(err, pool.Delete(ctx, name))
		}
	}
	after, listErr := poolCopies(ctx, pool)
	if listErr == nil {
		st.Pool = after
	}
	return errors.Join(err, listErr)
}

func put(ctx context.Context, pool poolStore, dir *os.Root, c configbackup.Copy) error {
	f, err := dir.Open(filepath.Join(configbackup.CopyDirectory, c.Name))
	if err != nil {
		return err
	}
	defer f.Close()
	sum := sha256.New()
	if n, err := io.Copy(sum, io.LimitReader(f, c.Size+1)); err != nil || n != c.Size {
		return errors.New("copy changed")
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	return pool.Put(ctx, c.Name, f, c.Size, hex.EncodeToString(sum.Sum(nil)))
}

// fetch puts a stored copy where an uploaded file would lie. What it holds is
// checked afterwards like any other file.
func (r *restorer) fetch(ctx context.Context, name string) error {
	if _, ok := configbackup.CopyTime(name); !ok {
		return refusal("request")
	}
	dir, err := os.OpenRoot(r.dir)
	if err != nil {
		return err
	}
	defer dir.Close()
	if err = dir.Remove(configbackup.UploadFile); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	out, err := dir.OpenFile(configbackup.UploadFile, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	from, err := dir.Open(filepath.Join(configbackup.CopyDirectory, name))
	if err == nil {
		_, err = io.Copy(out, io.LimitReader(from, configbackup.MaxUpload+1))
		from.Close()
	} else if errors.Is(err, fs.ErrNotExist) {
		err = r.fromPool(ctx, name, out)
	}
	if err = errors.Join(err, out.Close()); err != nil {
		_ = dir.Remove(configbackup.UploadFile)
		if errors.Is(err, syscall.ENOSPC) {
			return err
		}
		fmt.Fprintln(r.log, "copy:", err)
		return refusal("copy")
	}
	return nil
}

func (r *restorer) fromPool(ctx context.Context, name string, w io.Writer) error {
	ctx, cancel := context.WithTimeout(ctx, poolTime)
	defer cancel()
	pool, err := openPool(r.root)
	if err != nil {
		return err
	}
	return pool.Get(ctx, name, w, configbackup.MaxUpload)
}
