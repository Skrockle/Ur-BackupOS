package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"path/filepath"
	"strings"

	"ur-backupos/internal/agentprov"
)

// runAgentProvision prepares one single-host agent backup path. The server
// must be stopped (exclusive local state access). Nothing secret is printed.
func runAgentProvision(ctx context.Context, args []string, out io.Writer) error {
	flags := flag.NewFlagSet("agent-provision", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	dir := flags.String("dir", "", "absolute state directory (server stopped)")
	base := flags.String("base", "", "absolute new private directory")
	engine := flags.String("engine", "", "absolute pinned engine binary")
	launcher := flags.String("launcher", "", "absolute source launcher binary")
	source := flags.String("source-root", "", "absolute directory to back up")
	policy := flags.String("policy", "", "existing backup plan ID")
	agent := flags.String("agent-id", "", "agent identity (default agent-<plan>)")
	controller := flags.String("controller-url", "", "https URL of the server for the agent configuration")
	restoreRoot := flags.String("restore-root", "", "existing private directory for restore targets (default: new directory in base)")
	exclude := flags.String("exclude", "", "comma separated relative paths to exclude")
	if flags.Parse(args) != nil || flags.NArg() != 0 {
		return errors.New("invalid agent-provision arguments")
	}
	for _, p := range []string{*dir, *base, *engine, *launcher, *source} {
		if !filepath.IsAbs(p) {
			return errors.New("invalid agent-provision arguments")
		}
	}
	if *restoreRoot != "" && !filepath.IsAbs(*restoreRoot) {
		return errors.New("invalid agent-provision arguments")
	}
	var ex []string
	for _, e := range strings.Split(*exclude, ",") {
		if e = strings.TrimSpace(e); e != "" {
			ex = append(ex, e)
		}
	}
	res, err := agentprov.Provision(ctx, agentprov.Options{StateDir: *dir, Base: *base, Engine: *engine, Launcher: *launcher, SourceRoot: *source, Exclude: ex, PolicyID: *policy, AgentID: *agent, Controller: *controller, RestoreRoot: *restoreRoot})
	if err != nil {
		return err
	}
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	return enc.Encode(res)
}
