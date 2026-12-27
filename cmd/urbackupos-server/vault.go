package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"path/filepath"

	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/state"
	"ur-backupos/internal/strictjson"
)

func isVaultCommand(command string) bool {
	switch command {
	case "vault-init", "vault-rekey", "vault-put", "vault-list", "vault-audit", "vault-export", "vault-restore":
		return true
	}
	return false
}

func runVault(ctx context.Context, args []string, out io.Writer) (result error) {
	reject := errors.New("invalid private vault command")
	if ctx.Err() != nil {
		return reject
	}
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var dir, recipient, identity, request, stage, destination, bundle, stateOut, keyOut string
	paths := []*string{}
	add := func(name string, target *string) {
		flags.StringVar(target, name, "", "absolute private path")
		paths = append(paths, target)
	}
	if args[0] == "vault-restore" {
		add("bundle", &bundle)
		add("identity", &identity)
		add("state-out", &stateOut)
		add("key-out", &keyOut)
	} else {
		add("dir", &dir)
		switch args[0] {
		case "vault-init":
			add("recipient", &recipient)
		case "vault-rekey":
			add("identity", &identity)
			add("recipient", &recipient)
		case "vault-put":
			add("request", &request)
		case "vault-export":
			add("identity", &identity)
			add("recipient", &recipient)
			add("stage", &stage)
			add("out", &destination)
		}
	}
	if flags.Parse(args[1:]) != nil || flags.NArg() != 0 {
		return reject
	}
	for _, path := range paths {
		if !filepath.IsAbs(*path) {
			return reject
		}
	}
	if args[0] == "vault-restore" {
		if err := state.RestoreVaultRecovery(ctx, bundle, identity, stateOut, keyOut); err != nil {
			return err
		}
		return json.NewEncoder(out).Encode(struct {
			Restored bool `json:"restored"`
			Pending  bool `json:"recovery_pending"`
		}{true, true})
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
	owner := state.LocalVaultCaller()
	var response any
	switch args[0] {
	case "vault-init":
		err = store.InitializeVault(ctx, owner, recipient)
		response = struct {
			Initialized bool `json:"vault_initialized"`
		}{true}
	case "vault-rekey":
		err = store.RekeyVault(ctx, owner, identity, recipient)
		response = struct {
			Rekeyed bool `json:"vault_rekeyed"`
		}{true}
	case "vault-put":
		var input struct {
			ID         string `json:"id"`
			Source     string `json:"source_id"`
			Repository string `json:"repository_id"`
			Purpose    string `json:"purpose"`
			Expected   int    `json:"expected_version"`
			ValueFile  string `json:"value_file"`
		}
		data, readErr := privatefs.ReadPrivate(request, 16<<10)
		if readErr != nil || strictjson.Decode(data, &input) != nil || !filepath.IsAbs(input.ValueFile) {
			return reject
		}
		value, readErr := privatefs.ReadPrivate(input.ValueFile, state.MaxSecretBytes)
		if readErr != nil {
			return reject
		}
		defer clear(value)
		m := state.VaultSecret{ID: input.ID, SourceID: input.Source, RepositoryID: input.Repository, Purpose: input.Purpose}
		err = store.PutVaultSecret(ctx, owner, m, input.Expected, value)
		m.Version = input.Expected + 1
		response = m
	case "vault-list":
		response, err = store.ListVault(ctx, owner)
	case "vault-audit":
		response, err = store.VaultAuditAll(ctx, owner)
	case "vault-export":
		err = store.ExportVaultRecovery(ctx, owner, identity, recipient, stage, destination)
		response = struct {
			Exported bool `json:"recovery_exported"`
		}{true}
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
	return json.NewEncoder(out).Encode(response)
}
