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
	"syscall"

	"ur-backupos/internal/auditnet"
	"ur-backupos/internal/buildinfo"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/strictjson"
	"ur-backupos/internal/witness"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx, os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "witness:", err)
		os.Exit(1)
	}
}
func run(ctx context.Context, args []string, out io.Writer) error {
	if len(args) == 1 && args[0] == "--version" {
		return json.NewEncoder(out).Encode(buildinfo.Current("urbackupos-witness"))
	}
	reject := errors.New("invalid private witness command")
	if len(args) == 0 {
		return reject
	}
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	switch args[0] {
	case "record":
		dir := flags.String("dir", "", "private witness directory")
		id := flags.String("id", "", "public record identifier")
		if flags.Parse(args[1:]) != nil || flags.NArg() != 0 {
			return reject
		}
		store, err := witness.Open(ctx, *dir)
		if err != nil {
			return err
		}
		data, readErr := store.ReadRecord(ctx, *id)
		closeErr := store.Close()
		if readErr != nil || closeErr != nil {
			return reject
		}
		return json.NewEncoder(out).Encode(data)
	case "init":
		dir := flags.String("dir", "", "new private directory")
		instance := flags.String("instance", "", "controller instance identifier")
		writer := flags.String("writer-fingerprint", "", "public writer fingerprint")
		if flags.Parse(args[1:]) != nil || flags.NArg() != 0 {
			return reject
		}
		s, err := witness.Initialize(ctx, *dir, *instance, *writer)
		if err != nil {
			return err
		}
		if err = s.Close(); err != nil {
			return err
		}
		return json.NewEncoder(out).Encode(struct {
			Initialized bool `json:"initialized"`
		}{true})
	case "serve":
		path := flags.String("config", "", "private server configuration")
		if flags.Parse(args[1:]) != nil || flags.NArg() != 0 {
			return reject
		}
		data, err := privatefs.ReadPrivate(*path, 16<<10)
		var cfg auditnet.ServerConfig
		if err != nil || strictjson.Decode(data, &cfg) != nil {
			return reject
		}
		server, err := auditnet.NewServer(cfg)
		if err != nil {
			return err
		}
		return server.Run(ctx)
	}
	return reject
}
