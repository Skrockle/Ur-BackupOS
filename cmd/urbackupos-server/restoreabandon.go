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

func isRestoreAbandonCommand(name string) bool {
	return name == "restore-abandon" || name == "restore-orphan-aside"
}

// runRestoreAbandon is the operator path of #103. The server must be stopped.
//
//	restore-abandon --config C --job J --execution E --reason R
//	restore-orphan-aside --config C --execution E --reason R
func runRestoreAbandon(ctx context.Context, args []string, out io.Writer) error {
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	path := flags.String("config", "", "owner-only server configuration")
	job := flags.String("job", "", "restore job id")
	execution := flags.String("execution", "", "execution id to close")
	reason := flags.String("reason", "", "operator reason, at most 200 printable characters")
	if flags.Parse(args[1:]) != nil || flags.NArg() != 0 || !filepath.IsAbs(*path) || *execution == "" || *reason == "" {
		return errors.New("invalid " + args[0] + " arguments")
	}
	cfg, err := readServerConfig(*path)
	if err != nil {
		return err
	}
	var result server.AbandonResult
	if args[0] == "restore-abandon" {
		if *job == "" {
			return errors.New("invalid restore-abandon arguments")
		}
		result, err = server.AbandonRestore(ctx, cfg, *job, *execution, *reason)
	} else {
		if *job != "" {
			return errors.New("invalid restore-orphan-aside arguments")
		}
		result, err = server.AbandonOrphanRestoreBox(ctx, cfg, *execution, *reason)
	}
	if encodeErr := json.NewEncoder(out).Encode(result); encodeErr != nil && err == nil {
		err = encodeErr
	}
	return err
}
