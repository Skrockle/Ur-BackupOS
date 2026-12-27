package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"path/filepath"
	"time"

	"ur-backupos/internal/state"
)

// runRescueAdministrator is the last step of the emergency menu, after it
// checked the recovery key. The server must be stopped. The one-time password
// goes to standard output, which the menu reads; never into a log.
//
//	administrator-rescue --config C --id I
func runRescueAdministrator(ctx context.Context, args []string, out io.Writer) (result error) {
	flags := flag.NewFlagSet("administrator-rescue", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	path := flags.String("config", "", "owner-only server configuration")
	id := flags.String("id", "", "administrator account")
	if flags.Parse(args) != nil || flags.NArg() != 0 || !filepath.IsAbs(*path) || *id == "" {
		return errors.New("usage: administrator-rescue --config C --id I")
	}
	cfg, err := readServerConfig(*path)
	if err != nil {
		return err
	}
	store, err := state.Open(ctx, cfg.StateDir)
	if err != nil {
		return errors.New("state unavailable (is the server stopped?)")
	}
	defer func() { result = errors.Join(result, store.Close()) }()
	password, administrators, err := store.RescueAdministrator(ctx, *id, time.Now().UTC())
	if err != nil && !errors.Is(err, state.ErrNoAdministrator) {
		return errors.New("administrator not reset")
	}
	return json.NewEncoder(out).Encode(struct {
		Password       string   `json:"password,omitempty"`
		Administrators []string `json:"administrators"`
	}{password, administrators})
}
