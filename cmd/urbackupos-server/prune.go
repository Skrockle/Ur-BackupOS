package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"path/filepath"
	"time"

	"ur-backupos/internal/state"
)

func isPruneCommand(command string) bool {
	return command == "prune-request"
}

// runPruneRequest admits one queued prune job with its retention parameters
// over the shared owner. The request is a durable admission record, never a
// deletion permission: the native execution stays gated by the runner, the
// resource locks and the fresh retention computation.
func runPruneRequest(ctx context.Context, args []string, out io.Writer) (result error) {
	reject := errors.New("invalid prune request command")
	if ctx.Err() != nil {
		return reject
	}
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var dir, policy, window string
	keepLast := 0
	flags.StringVar(&dir, "dir", "", "absolute private state path")
	flags.StringVar(&policy, "policy", "", "backup policy identifier")
	flags.StringVar(&window, "window", "", "protection window duration (e.g. 24h)")
	flags.IntVar(&keepLast, "keep-last", 0, "newest points kept regardless of age")
	if flags.Parse(args[1:]) != nil || flags.NArg() != 0 {
		return reject
	}
	if !filepath.IsAbs(dir) || dir == "" || policy == "" || window == "" {
		return reject
	}
	duration, err := time.ParseDuration(window)
	if err != nil || duration < time.Minute {
		return reject
	}
	b := make([]byte, 16)
	if _, err = rand.Read(b); err != nil {
		return err
	}
	id := hex.EncodeToString(b)
	store, err := state.Open(ctx, dir)
	if err != nil {
		return err
	}
	defer func() {
		if store != nil {
			result = errors.Join(result, store.Close())
		}
	}()
	if err = store.CreatePruneRequest(ctx, state.LocalVaultCaller(), id, policy, duration, keepLast); err != nil {
		return err
	}
	if err = store.Close(); err != nil {
		return err
	}
	store = nil
	return json.NewEncoder(out).Encode(struct {
		JobID    string `json:"job_id"`
		PolicyID string `json:"policy_id"`
		Window   int64  `json:"window_seconds"`
		KeepLast int    `json:"keep_last"`
	}{id, policy, int64(duration / time.Second), keepLast})
}
