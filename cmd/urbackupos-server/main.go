// urbackupos-server runs the authenticated native development server.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"ur-backupos/internal/buildinfo"
	"ur-backupos/internal/heldsocket"
	"ur-backupos/internal/server"
	"ur-backupos/internal/state"
)

// restartExitCode asks systemd for a new start (RestartForceExitStatus in
// urbackupos-server.service); it is no failure.
const restartExitCode = 75

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx, os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "server:", err)
		if errors.Is(err, server.ErrRestart) {
			os.Exit(restartExitCode)
		}
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, out io.Writer) error {
	if len(args) > 0 && args[0] == "support-summary" {
		return runSupportSummary(ctx, args[1:], out)
	}
	if len(args) > 0 && args[0] == "power-preview" {
		return runPowerPreview(ctx, args, out)
	}
	if len(args) == 1 && args[0] == "--version" {
		return json.NewEncoder(out).Encode(buildinfo.Current("urbackupos-server"))
	}
	if len(args) > 0 && (args[0] == "state-init" || args[0] == "state-backup" || args[0] == "state-migrate") {
		return runState(ctx, args, out)
	}
	if len(args) > 0 && (args[0] == "identity-invite" || args[0] == "identity-revoke" || args[0] == "identity-audit") {
		return runIdentity(ctx, args, out)
	}
	if len(args) > 0 && (args[0] == "secret-key-init" || args[0] == "pki-ca-init" || args[0] == "pki-request" || args[0] == "pki-issue" || args[0] == "pki-root-init" || args[0] == "pki-intermediate-request" || args[0] == "pki-intermediate-issue") {
		return runPKI(ctx, args, out)
	}
	if len(args) > 0 && args[0] == "appliance-init" {
		return runApplianceInit(ctx, args[1:], out)
	}
	if len(args) > 0 && args[0] == "appliance-address" {
		return runApplianceAddress(ctx, args[1:], out)
	}
	if len(args) > 0 && args[0] == "config-restore" {
		return runConfigRestore(ctx, args[1:], out)
	}
	if len(args) > 0 && args[0] == "local-jobs-init" {
		return runLocalJobsInit(ctx, args[1:], out)
	}
	if len(args) > 0 && isConsoleAccountCommand(args[0]) {
		return runConsoleAccount(ctx, args, out)
	}
	if len(args) > 0 && args[0] == "administrator-rescue" {
		return runRescueAdministrator(ctx, args[1:], out)
	}
	if len(args) > 0 && isRestoreAbandonCommand(args[0]) {
		return runRestoreAbandon(ctx, args, out)
	}
	if len(args) > 0 && args[0] == "agent-provision" {
		return runAgentProvision(ctx, args[1:], out)
	}
	if len(args) > 0 && args[0] == "s3-source-provision" {
		return runS3SourceProvision(ctx, args[1:], out)
	}
	if len(args) > 0 && isPruneCommand(args[0]) {
		return runPruneRequest(ctx, args, out)
	}
	if len(args) > 0 && isVaultCommand(args[0]) {
		return runVault(ctx, args, out)
	}
	if len(args) > 0 && isAuditCommand(args[0]) {
		return runAudit(ctx, args, out)
	}
	if len(args) == 0 || args[0] != "serve" {
		return errors.New("usage: urbackupos-server serve --config <absolute-private-config.json> [--appliance]")
	}
	flags := flag.NewFlagSet("server", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	path := flags.String("config", "", "owner-only server configuration")
	appliance := flags.Bool("appliance", false, "add the settings every appliance has")
	if flags.Parse(args[1:]) != nil || flags.NArg() != 0 || !filepath.IsAbs(*path) {
		return errors.New("invalid server arguments")
	}
	sockets := heldsocket.Receive()
	read := readServerConfig
	if *appliance {
		read = readApplianceConfig
	}
	return serve(ctx, sockets, func() (server.Config, error) { return read(*path) })
}

// serve starts the server again in this process when it ended in order to take
// over new plans: whoever is signed in stays so. Anything else ends the
// process, and systemd decides (urbackupos-server.service).
func serve(ctx context.Context, sockets *heldsocket.Sockets, read func() (server.Config, error)) error {
	var ended *server.Server
	for {
		cfg, err := read()
		if err != nil {
			return err
		}
		s, err := server.New(cfg)
		if err != nil {
			return err
		}
		s.UseSockets(sockets)
		s.AdoptSessions(ended)
		// Not errors.Is: joined with another error, something did not end.
		if err = s.Run(ctx); err != server.ErrRestart || ctx.Err() != nil {
			return err
		}
		ended = s
	}
}

func runState(ctx context.Context, args []string, out io.Writer) (result error) {
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	dir := flags.String("dir", "", "absolute private state directory")
	var destination *string
	if args[0] == "state-backup" {
		destination = flags.String("out", "", "absolute new backup directory")
	}
	if args[0] == "state-migrate" {
		destination = flags.String("backup", "", "absolute new pre-migration backup directory")
	}
	if flags.Parse(args[1:]) != nil || flags.NArg() != 0 || !filepath.IsAbs(*dir) || (destination != nil && !filepath.IsAbs(*destination)) {
		return errors.New("invalid state command arguments")
	}
	if args[0] == "state-migrate" {
		if err := state.Migrate(ctx, *dir, *destination); err != nil {
			return err
		}
		return json.NewEncoder(out).Encode(struct {
			Migrated bool `json:"migrated"`
			Schema   int  `json:"schema"`
		}{true, state.SchemaVersion})
	}
	var store *state.Store
	var err error
	if args[0] == "state-init" {
		store, err = state.Initialize(ctx, *dir)
	} else {
		store, err = state.Open(ctx, *dir)
	}
	if err != nil {
		return err
	}
	defer func() {
		if store != nil {
			result = errors.Join(result, store.Close())
		}
	}()
	if destination != nil {
		if err = store.Backup(ctx, *destination); err != nil {
			return err
		}
		if err = store.Close(); err != nil {
			return err
		}
		store = nil
		return json.NewEncoder(out).Encode(struct {
			Verified bool `json:"backup_verified"`
		}{true})
	}
	if err = store.Close(); err != nil {
		return err
	}
	store = nil
	return json.NewEncoder(out).Encode(struct {
		Initialized bool `json:"initialized"`
	}{true})
}
