// urbackupos-server runs the authenticated read-only development server.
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
	"ur-backupos/internal/server"
	"ur-backupos/internal/strictjson"
	"ur-backupos/internal/updates"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx, os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "server:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, out io.Writer) error {
	if len(args) == 1 && args[0] == "--version" {
		return json.NewEncoder(out).Encode(buildinfo.Current("urbackupos-server"))
	}
	if len(args) == 0 || args[0] != "serve" {
		return errors.New("usage: urbackupos-server serve --config <absolute-private-config.json>")
	}
	flags := flag.NewFlagSet("server", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	path := flags.String("config", "", "owner-only server configuration")
	if flags.Parse(args[1:]) != nil || flags.NArg() != 0 || !filepath.IsAbs(*path) {
		return errors.New("invalid server arguments")
	}
	data, err := updates.ReadLocal(*path, 16<<10, true)
	if err != nil {
		return errors.New("invalid private server configuration file")
	}
	var cfg server.Config
	if strictjson.Decode(data, &cfg) != nil {
		return errors.New("invalid server configuration")
	}
	s, err := server.New(cfg)
	if err != nil {
		return err
	}
	return s.Run(ctx)
}
