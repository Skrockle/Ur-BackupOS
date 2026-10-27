package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"path/filepath"

	"ur-backupos/internal/auditnet"
	"ur-backupos/internal/state"
)

func isAuditCommand(command string) bool {
	switch command {
	case "audit-status", "audit-publish", "recovery-admin-request", "recovery-admin-enable":
		return true
	}
	return false
}
func runAudit(ctx context.Context, args []string, out io.Writer) (result error) {
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var dir, config, recipient, destination, authority, writer, certificate, ca string
	paths := []*string{}
	add := func(name string, p *string) {
		flags.StringVar(p, name, "", "absolute private path")
		paths = append(paths, p)
	}
	add("dir", &dir)
	switch args[0] {
	case "audit-publish":
		add("config", &config)
	case "recovery-admin-request":
		add("recipient", &recipient)
		add("out", &destination)
	case "recovery-admin-enable":
		add("authority-config", &authority)
		add("writer-config", &writer)
		add("admin-certificate", &certificate)
		add("client-ca", &ca)
	}
	reject := errors.New("invalid private audit command")
	if ctx.Err() != nil || flags.Parse(args[1:]) != nil || flags.NArg() != 0 {
		return reject
	}
	for _, p := range paths {
		if !filepath.IsAbs(*p) {
			return reject
		}
	}
	store, err := state.Open(ctx, dir)
	if err != nil {
		return err
	}
	defer func() {
		if store != nil {
			result = errors.Join(result, store.Close())
		}
	}()
	var value any
	switch args[0] {
	case "audit-status":
		value, err = store.AuditStatus(ctx)
	case "audit-publish":
		client, e := auditnet.LoadClient(config)
		if e != nil {
			return e
		}
		err = store.PublishAudit(ctx, client)
		if err == nil {
			value, err = store.AuditStatus(ctx)
		}
	case "recovery-admin-request":
		err = store.PrepareRecoveryAdministrator(ctx, recipient, destination)
		value = struct {
			Created bool `json:"created"`
		}{true}
	case "recovery-admin-enable":
		officer, e := auditnet.LoadClient(authority)
		if e != nil {
			return e
		}
		collector, e := auditnet.LoadClient(writer)
		if e != nil {
			return e
		}
		err = store.EnableRecoveryAdministration(ctx, officer, collector, certificate, ca)
		value = struct {
			Administration bool `json:"administration_enabled"`
			ReadOnly       bool `json:"read_only"`
			Pending        bool `json:"recovery_pending"`
		}{true, true, true}
	default:
		return reject
	}
	if err != nil {
		return err
	}
	if err = store.Close(); err != nil {
		return err
	}
	store = nil
	return json.NewEncoder(out).Encode(value)
}
