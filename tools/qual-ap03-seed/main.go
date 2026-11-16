// qual-ap03-seed seeds the isolated AP03 lab state on the test appliance:
// one source and one target repository created through the common audited
// CreateConfiguration owner (LocalVaultCaller). Lab-only: it registers no
// production adapter, grants no network authority and is not a second
// control-plane implementation.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"ur-backupos/internal/state"
)

func main() {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := run(ctx, os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "qual-ap03-seed:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, out io.Writer) error {
	flags := flag.NewFlagSet("qual-ap03-seed", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	dir := flags.String("dir", "", "absolute existing private state directory")
	sourceID := flags.String("source-id", "", "source identifier to create")
	targetID := flags.String("target-id", "", "target repository identifier to create")
	if flags.Parse(args) != nil || flags.NArg() != 0 || !filepath.IsAbs(*dir) || *sourceID == "" || *targetID == "" {
		return errors.New("usage: qual-ap03-seed --dir <absolute-private-state> --source-id <id> --target-id <id>")
	}
	store, err := state.Open(ctx, *dir)
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()
	c := state.LocalVaultCaller()
	if err := store.CreateConfiguration(ctx, c, state.Configuration{Source: &state.Source{ID: *sourceID, Kind: "linux"}}); err != nil {
		return err
	}
	if err := store.CreateConfiguration(ctx, c, state.Configuration{Target: &state.Target{ID: *targetID, Kind: "local"}}); err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(struct {
		Seeded bool   `json:"seeded"`
		Source string `json:"source"`
		Target string `json:"target"`
	}{true, *sourceID, *targetID})
}
