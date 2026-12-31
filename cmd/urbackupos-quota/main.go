// urbackupos-quota is the narrow privileged helper that sets or clears the
// hard quota of one RustFS bucket on request of the console, and reads what the
// buckets of the computers hold.
//
//	urbackupos-quota handle request.json status.json endpoint ca-file key-file
//	urbackupos-quota usage status.json endpoint ca-file key-file (changes nothing)
//
// The request is written by the unprivileged server into a private spool
// directory. This helper reads it without following symlinks, accepts only a
// valid bucket name and a quota of 0 or 1 GB to 1 PB, changes the quota with
// the engine key only it can read, reads the quota back and writes the status.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"ur-backupos/internal/poolusage"
	"ur-backupos/internal/restic"
	"ur-backupos/internal/rustfsiam"
	"ur-backupos/internal/spool"
	"ur-backupos/internal/strictjson"
)

const (
	minQuota = rustfsiam.MinBucketQuota
	maxQuota = rustfsiam.MaxBucketQuota
)

type request struct {
	Action      string    `json:"action"` // set | clear
	Bucket      string    `json:"bucket"`
	QuotaBytes  uint64    `json:"quota_bytes"`
	RequestedAt time.Time `json:"requested_at"`
}

type status struct {
	State      string    `json:"state"` // done | failed
	Bucket     string    `json:"bucket"`
	QuotaBytes uint64    `json:"quota_bytes"`
	At         time.Time `json:"at"`
	Error      string    `json:"error"`
}

// engine is the part of the admin client the helper uses.
type engine interface {
	SetBucketQuota(context.Context, string, uint64) error
	ClearBucketQuota(context.Context, string) error
	BucketQuota(context.Context, string) (uint64, error)
	SourceBuckets(context.Context) ([]poolusage.Bucket, error)
}

func main() {
	os.Exit(run(os.Args[1:], func(endpoint, ca, key string) (engine, error) {
		access, secret, err := rustfsiam.ReadKeyFile(key)
		if err != nil {
			return nil, err
		}
		return rustfsiam.NewAdmin(endpoint, ca, access, secret, nil)
	}, os.Stderr))
}

func readRequest(path string) (request, error) {
	var req request
	f, err := os.OpenFile(path, os.O_RDONLY|oNoFollow, 0)
	if err != nil {
		return req, errors.New("request unreadable")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 4<<10 {
		return req, errors.New("request must be a regular file up to 4 KiB")
	}
	data, err := io.ReadAll(io.LimitReader(f, 4<<10))
	if err != nil || strictjson.Decode(data, &req) != nil {
		return req, errors.New("invalid request")
	}
	return req, nil
}

// writeStatus creates the file exclusively under a random name and renames
// it over the target; the spool directory belongs to the unprivileged server.
func writeStatus(path string, s status) error {
	s.At = time.Now().UTC()
	data, _ := json.Marshal(s)
	suffix := make([]byte, 8)
	if _, err := rand.Read(suffix); err != nil {
		return err
	}
	tmp := path + "." + hex.EncodeToString(suffix) + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL|oNoFollow, 0o644)
	if err != nil {
		return err
	}
	if _, err = f.Write(data); err == nil {
		err = f.Close()
	} else {
		f.Close()
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// usage writes one round of measurements. After a failure the last one stays
// until it is too old.
func usage(statusPath string, connect func() (engine, error), stderr io.Writer) int {
	e, err := connect()
	if err != nil {
		fmt.Fprintln(stderr, "error: engine key or endpoint unusable")
		return 1
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	buckets, err := e.SourceBuckets(ctx)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	if err = spool.Write(statusPath, poolusage.Status{At: time.Now().UTC(), Buckets: buckets}, 0o644); err != nil {
		fmt.Fprintln(stderr, "error: status not written")
		return 1
	}
	return 0
}

func run(args []string, connect func(endpoint, ca, key string) (engine, error), stderr io.Writer) int {
	if len(args) == 5 && args[0] == "usage" && filepath.IsAbs(args[1]) && filepath.IsAbs(args[3]) && filepath.IsAbs(args[4]) {
		return usage(args[1], func() (engine, error) { return connect(args[2], args[3], args[4]) }, stderr)
	}
	if len(args) != 6 || args[0] != "handle" || !filepath.IsAbs(args[1]) || !filepath.IsAbs(args[2]) || !filepath.IsAbs(args[4]) || !filepath.IsAbs(args[5]) {
		fmt.Fprintln(stderr, "usage: urbackupos-quota handle request.json status.json endpoint ca-file key-file | usage status.json endpoint ca-file key-file")
		return 2
	}
	statusPath := args[2]
	req, err := readRequest(args[1])
	fail := func(err error) int {
		fmt.Fprintln(stderr, "error:", err)
		_ = writeStatus(statusPath, status{State: "failed", Bucket: req.Bucket, QuotaBytes: req.QuotaBytes, Error: err.Error()})
		return 1
	}
	if err != nil {
		return fail(err)
	}
	// The request is consumed once; a failed run needs a new request.
	_ = os.Remove(args[1])
	switch {
	case !restic.S3BucketValid(req.Bucket):
		return fail(errors.New("invalid bucket name"))
	case req.Action == "set" && (req.QuotaBytes < minQuota || req.QuotaBytes > maxQuota):
		return fail(errors.New("quota outside 1 GB to 1 PB"))
	case req.Action == "clear" && req.QuotaBytes != 0:
		return fail(errors.New("clear request carries a quota"))
	case req.Action != "set" && req.Action != "clear":
		return fail(errors.New("unknown action"))
	}
	e, err := connect(args[3], args[4], args[5])
	if err != nil {
		return fail(errors.New("engine key or endpoint unusable"))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if req.Action == "set" {
		err = e.SetBucketQuota(ctx, req.Bucket, req.QuotaBytes)
	} else {
		err = e.ClearBucketQuota(ctx, req.Bucket)
	}
	if err != nil {
		return fail(err)
	}
	got, err := e.BucketQuota(ctx, req.Bucket)
	if err != nil {
		return fail(err)
	}
	if got != req.QuotaBytes {
		return fail(fmt.Errorf("engine reports quota %d after the change", got))
	}
	if writeStatus(statusPath, status{State: "done", Bucket: req.Bucket, QuotaBytes: req.QuotaBytes}) != nil {
		fmt.Fprintln(stderr, "error: status not written")
		return 1
	}
	return 0
}
