package main

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"path/filepath"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/server"
	"ur-backupos/internal/state"
	"ur-backupos/internal/strictjson"
	"ur-backupos/internal/updates"
)

func readServerConfig(path string) (server.Config, error) {
	var cfg server.Config
	if !filepath.IsAbs(path) {
		return cfg, errors.New("invalid private server configuration")
	}
	data, err := updates.ReadLocal(path, 16<<10, true)
	if err != nil || strictjson.Decode(data, &cfg) != nil {
		return cfg, errors.New("invalid private server configuration")
	}
	return cfg, nil
}

func runIdentity(ctx context.Context, args []string, out io.Writer) (result error) {
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var configPath, requestPath, tokenPath, dir, id *string
	if args[0] == "identity-invite" {
		configPath = flags.String("config", "", "private server configuration")
		requestPath = flags.String("request", "", "private identity request JSON")
		tokenPath = flags.String("token-out", "", "new private token file")
	} else {
		dir = flags.String("dir", "", "existing state directory")
		if args[0] == "identity-revoke" {
			id = flags.String("id", "", "identity to revoke permanently")
		}
	}
	if flags.Parse(args[1:]) != nil || flags.NArg() != 0 {
		return errors.New("invalid identity command arguments")
	}
	var store *state.Store
	defer func() {
		if store != nil {
			result = errors.Join(result, store.Close())
		}
	}()
	if args[0] == "identity-invite" {
		cfg, err := readServerConfig(*configPath)
		if err != nil {
			return err
		}
		if !cfg.ManagedIdentities || !filepath.IsAbs(cfg.StateDir) || !filepath.IsAbs(*requestPath) || !filepath.IsAbs(*tokenPath) || !filepath.IsAbs(cfg.ClientCAFile) {
			return errors.New("invalid managed identity paths or mode")
		}
		var request struct {
			ID           string      `json:"id"`
			Role         access.Role `json:"role"`
			Sources      []string    `json:"source_ids"`
			Repositories []string    `json:"repository_ids"`
			Certificate  string      `json:"certificate_file"`
		}
		data, err := updates.ReadLocal(*requestPath, 16<<10, true)
		if err != nil || strictjson.Decode(data, &request) != nil || !filepath.IsAbs(request.Certificate) {
			return errors.New("invalid private identity request")
		}
		ca, err := updates.ReadLocal(cfg.ClientCAFile, 64<<10, false)
		if err != nil {
			return errors.New("invalid client CA file")
		}
		roots := x509.NewCertPool()
		if !roots.AppendCertsFromPEM(ca) {
			return errors.New("invalid client CA")
		}
		pem, err := updates.ReadLocal(request.Certificate, 16<<10, false)
		if err != nil {
			return errors.New("invalid public certificate file")
		}
		verify := access.VerifyClientPEM
		if request.Role == access.Agent {
			verify = access.VerifyAgentPEM
		}
		cert, err := verify(pem, roots, time.Now())
		if err != nil {
			return err
		}
		bindings, err := cfg.BootstrapBindings()
		if err != nil {
			return err
		}
		for fp, binding := range bindings {
			if fp == cert.Fingerprint() || binding.ID == request.ID {
				return errors.New("managed invitation overlaps bootstrap identity")
			}
		}
		store, err = state.Open(ctx, cfg.StateDir)
		if err != nil {
			return err
		}
		if err = store.CheckBootstrapBindings(ctx, bindings); err != nil {
			return err
		}
		p := access.Principal{ID: request.ID, Role: request.Role, SourceIDs: request.Sources, RepositoryIDs: request.Repositories}
		if err = store.InviteIdentityFile(ctx, p, cert, *tokenPath, time.Now()); err != nil {
			return err
		}
		if err = store.Close(); err != nil {
			return err
		}
		store = nil
		return json.NewEncoder(out).Encode(struct {
			Invited bool `json:"invited"`
		}{true})
	}
	if !filepath.IsAbs(*dir) {
		return errors.New("invalid identity state path")
	}
	var err error
	store, err = state.Open(ctx, *dir)
	if err != nil {
		return err
	}
	if args[0] == "identity-revoke" {
		if err = store.RevokeIdentity(ctx, *id, time.Now()); err != nil {
			return err
		}
		if err = store.Close(); err != nil {
			return err
		}
		store = nil
		return json.NewEncoder(out).Encode(struct {
			Revoked bool `json:"revoked"`
		}{true})
	}
	audit, err := store.IdentityAuditAll(ctx)
	if err != nil {
		return err
	}
	if err = store.Close(); err != nil {
		return err
	}
	store = nil
	return json.NewEncoder(out).Encode(audit)
}
