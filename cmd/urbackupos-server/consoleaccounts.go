package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/state"
)

// consoleInput is where console account commands read the password; tests
// replace it. The password never appears in arguments, output or logs.
var consoleInput io.Reader = os.Stdin

func isConsoleAccountCommand(name string) bool {
	return name == "console-account-create" || name == "console-account-reset"
}

// runConsoleAccount manages console accounts (#105, stage 2). The server must
// be stopped: state.Open takes the exclusive state lock.
//
//	console-account-create --config C --id I --role R [--sources a,b] [--repos a,b] < password
//	console-account-reset --config C --id I < password
//
// A reset sets a new password, removes the second factor and lifts a lockout;
// the account enrolls a new factor at its next login.
func runConsoleAccount(ctx context.Context, args []string, out io.Writer) (result error) {
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	path := flags.String("config", "", "owner-only server configuration")
	id := flags.String("id", "", "console account id")
	var role, sources, repos *string
	if args[0] == "console-account-create" {
		role = flags.String("role", "", "administrator, backupoperator or auditor")
		sources = flags.String("sources", "", "comma-separated source scope")
		repos = flags.String("repos", "", "comma-separated repository scope")
	}
	if flags.Parse(args[1:]) != nil || flags.NArg() != 0 || !filepath.IsAbs(*path) || *id == "" {
		return errors.New("invalid " + args[0] + " arguments")
	}
	cfg, err := readServerConfig(*path)
	if err != nil {
		return err
	}
	if !cfg.ManagedIdentities || !filepath.IsAbs(cfg.StateDir) {
		return errors.New("console accounts require managed identities")
	}
	password, err := readConsolePassword(consoleInput)
	if err != nil {
		return err
	}
	store, err := state.Open(ctx, cfg.StateDir)
	if err != nil {
		return errors.New("state unavailable (is the server stopped?)")
	}
	defer func() { result = errors.Join(result, store.Close()) }()
	now := time.Now().UTC()
	report := struct {
		ID     string      `json:"id"`
		Role   access.Role `json:"role,omitempty"`
		Factor string      `json:"second_factor"`
	}{ID: *id, Factor: "enroll at next login"}
	if args[0] == "console-account-create" {
		p := access.Principal{ID: *id, Role: access.Role(*role), SourceIDs: splitScope(*sources), RepositoryIDs: splitScope(*repos)}
		if err := store.CreateConsoleAccount(ctx, p, password, now); err != nil {
			return errors.New("console account not created")
		}
		report.Role = p.Role
	} else if err := store.ResetConsoleAccount(ctx, *id, password, now); err != nil {
		return errors.New("console account not reset")
	}
	return json.NewEncoder(out).Encode(report)
}

func splitScope(v string) []string {
	if v == "" {
		return nil
	}
	return strings.Split(v, ",")
}

// readConsolePassword reads exactly one line; the store checks its length.
func readConsolePassword(r io.Reader) (string, error) {
	line, err := bufio.NewReader(io.LimitReader(r, 258)).ReadString('\n')
	if err != nil && !(errors.Is(err, io.EOF) && line != "") {
		return "", errors.New("password expected on standard input")
	}
	line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
	if line == "" || len(line) > 256 {
		return "", errors.New("password expected on standard input")
	}
	return line, nil
}
