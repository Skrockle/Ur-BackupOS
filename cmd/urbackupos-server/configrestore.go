package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"time"

	"ur-backupos/internal/server"
	"ur-backupos/internal/state"
)

// configRestoreAnswer goes to the root helper urbackupos-config. A reason says
// why the file cannot be used here.
type configRestoreAnswer struct {
	Reason string `json:"reason,omitempty"`
	state.SavedConfiguration
	Address string `json:"address"`
}

// runConfigRestore is the part of putting a configuration back that belongs to
// the server user (docs/architecture/2026-12-27-config-restore.md):
//
//	config-restore check --dir <extracted server directory>
//	config-restore finish --config C --actor A --content D --name N --created T
func runConfigRestore(ctx context.Context, args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: config-restore check|finish")
	}
	if os.Geteuid() == 0 {
		return errors.New("state is only touched as its owner")
	}
	flags := flag.NewFlagSet("config-restore", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	dir := flags.String("dir", "", "")
	path := flags.String("config", "", "")
	actor := flags.String("actor", "", "")
	content := flags.String("content", "", "")
	name := flags.String("name", "", "")
	created := flags.String("created", "", "")
	if flags.Parse(args[1:]) != nil || flags.NArg() != 0 {
		return errors.New("invalid config-restore arguments")
	}
	switch args[0] {
	case "check":
		if !filepath.IsAbs(*dir) {
			return errors.New("invalid config-restore arguments")
		}
		answer, err := checkSavedConfiguration(ctx, *dir)
		if err != nil {
			return err
		}
		return json.NewEncoder(out).Encode(answer)
	case "finish":
		at, err := time.Parse(time.RFC3339, *created)
		if err != nil || !filepath.IsAbs(*path) {
			return errors.New("invalid config-restore arguments")
		}
		cfg, err := readApplianceConfig(*path)
		if err != nil {
			return err
		}
		problems, err := server.FinishConfigRestore(ctx, cfg, server.RestoredConfig{Actor: *actor, Content: *content, Name: *name, Created: at.UTC(), At: time.Now().UTC()})
		for _, problem := range problems {
			fmt.Fprintln(out, "plan", problem)
		}
		return err
	}
	return errors.New("usage: config-restore check|finish")
}

// checkSavedConfiguration opens the extracted state the way the next start
// would, brings an older schema up and tells what it holds.
func checkSavedConfiguration(ctx context.Context, dir string) (configRestoreAnswer, error) {
	var answer configRestoreAnswer
	stateDir := filepath.Join(dir, "state")
	version, err := state.VerifySnapshot(ctx, stateDir)
	if errors.Is(err, state.ErrNewerSchema) {
		answer.Reason = "newer"
		return answer, nil
	}
	if err != nil {
		return answer, err
	}
	cfg, err := readApplianceConfig(filepath.Join(dir, applianceConfig))
	if err != nil {
		return answer, err
	}
	web, err := netip.ParseAddrPort(cfg.WebListen)
	// The file names its own places; on every appliance they are the same.
	if err != nil || cfg.StateDir != filepath.Join(applianceDirectory, "state") || cfg.AgentPlans == nil || cfg.AgentPlans.VaultIdentity != filepath.Join(applianceDirectory, "vault-key/identity.txt") {
		return answer, errors.New("configuration is not that of an appliance")
	}
	if cfg.AuditWitnessFile != "" {
		answer.Reason = "witness"
		return answer, nil
	}
	if version < state.SchemaVersion {
		before := filepath.Join(dir, "state-before-restore")
		if err = state.Migrate(ctx, stateDir, before); err != nil {
			return answer, err
		}
		if err = os.RemoveAll(before); err != nil {
			return answer, err
		}
	}
	store, err := state.OpenInspection(ctx, stateDir)
	if err != nil {
		return answer, err
	}
	found, err := store.CheckSaved(ctx, filepath.Join(dir, "vault-key/identity.txt"))
	if err = errors.Join(err, store.Close()); errors.Is(err, state.ErrWitnessed) {
		answer.Reason = "witness"
		return answer, nil
	}
	answer.SavedConfiguration, answer.Address = found, web.Addr().String()
	return answer, err
}
