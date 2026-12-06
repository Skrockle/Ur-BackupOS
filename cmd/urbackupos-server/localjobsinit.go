package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"path/filepath"

	"ur-backupos/internal/server"
)

// runLocalJobsInit creates the native runtime of the configured local_jobs
// section once. The server must be stopped; existing runtimes are refused.
func runLocalJobsInit(ctx context.Context, args []string, out io.Writer) error {
	flags := flag.NewFlagSet("local-jobs-init", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	path := flags.String("config", "", "owner-only server configuration")
	if flags.Parse(args) != nil || flags.NArg() != 0 || !filepath.IsAbs(*path) {
		return errors.New("invalid local-jobs-init arguments")
	}
	cfg, err := readServerConfig(*path)
	if err != nil {
		return err
	}
	if err = server.InitializeLocalJobs(ctx, cfg); err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(struct {
		Initialized bool `json:"initialized"`
	}{true})
}
