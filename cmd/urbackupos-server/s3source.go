package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"path/filepath"

	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/rustfsiam"
	"ur-backupos/internal/state"
	"ur-backupos/internal/strictjson"
)

// runS3SourceProvision creates the per-source RustFS identity for one S3
// binding: bucket with object lock, append-only policy, user, and both keys in
// the vault. The server must be stopped (exclusive local state access). It
// prints only the binding fragment with vault references.
func runS3SourceProvision(ctx context.Context, args []string, out io.Writer) (result error) {
	reject := errors.New("invalid s3-source-provision arguments")
	flags := flag.NewFlagSet("s3-source-provision", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	dir := flags.String("dir", "", "absolute state directory (server stopped)")
	request := flags.String("request", "", "absolute owner-only request JSON")
	keyFile := flags.String("maintenance-key", "", "absolute owner-only file: access key and secret key on two lines")
	if flags.Parse(args) != nil || flags.NArg() != 0 || !filepath.IsAbs(*dir) || !filepath.IsAbs(*request) || !filepath.IsAbs(*keyFile) {
		return reject
	}
	data, err := privatefs.ReadPrivate(*request, 16<<10)
	if err != nil {
		return reject
	}
	var r rustfsiam.Request
	if strictjson.Decode(data, &r) != nil || !filepath.IsAbs(r.CACertPath) {
		return reject
	}
	access, secret, err := readMaintenanceKey(*keyFile)
	if err != nil {
		return err
	}
	defer clear(access)
	defer clear(secret)
	admin, err := rustfsiam.NewAdmin(r.Endpoint, r.CACertPath, access, secret, nil)
	if err != nil {
		return reject
	}
	store, err := state.Open(ctx, *dir)
	if err != nil {
		return err
	}
	defer func() {
		if store != nil {
			result = errors.Join(result, store.Close())
		}
	}()
	res, err := rustfsiam.Provisioner{Admin: admin, MaintenanceAccess: access, MaintenanceSecret: secret}.Provision(ctx, store, r)
	if err != nil {
		return err
	}
	if err = store.Close(); err != nil {
		return err
	}
	store = nil
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	return enc.Encode(res)
}

// readMaintenanceKey reads the two-line key file the storage observer uses
// too: access key, then secret key, each optionally written as name=value.
func readMaintenanceKey(path string) ([]byte, []byte, error) {
	reject := errors.New("maintenance key file unreadable")
	data, err := privatefs.ReadPrivate(path, 4<<10)
	if err != nil {
		return nil, nil, reject
	}
	defer clear(data)
	var values [][]byte
	for _, line := range bytes.Split(data, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		if i := bytes.IndexByte(line, '='); i >= 0 {
			line = bytes.TrimSpace(line[i+1:])
		}
		values = append(values, append([]byte(nil), line...))
	}
	if len(values) != 2 || len(values[0]) < 3 || len(values[1]) < 8 || len(values[0]) > 128 || len(values[1]) > 128 {
		for _, v := range values {
			clear(v)
		}
		return nil, nil, reject
	}
	return values[0], values[1], nil
}
