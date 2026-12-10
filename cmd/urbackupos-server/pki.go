package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"path/filepath"

	"ur-backupos/internal/pki"
	"ur-backupos/internal/secrets"
	"ur-backupos/internal/state"
)

func runPKI(ctx context.Context, args []string, out io.Writer) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	destination := flags.String("out", "", "new absolute private bundle directory")
	var recipient, authority, identity, request, auditDir string
	if args[0] == "pki-ca-init" || args[0] == "pki-issue" || args[0] == "pki-root-init" || args[0] == "pki-intermediate-issue" {
		flags.StringVar(&auditDir, "audit-dir", "", "absolute initialized issuer audit state directory")
	}
	if args[0] == "pki-ca-init" || args[0] == "pki-request" || args[0] == "pki-root-init" || args[0] == "pki-intermediate-request" {
		flags.StringVar(&recipient, "recipient", "", "absolute X25519 recipient file")
	}
	if args[0] == "pki-issue" || args[0] == "pki-intermediate-issue" {
		flags.StringVar(&authority, "authority", "", "absolute private authority bundle directory")
		flags.StringVar(&identity, "identity", "", "absolute offline age identity file")
		flags.StringVar(&request, "request", "", "absolute public CSR file")
	}
	if flags.Parse(args[1:]) != nil || flags.NArg() != 0 || !filepath.IsAbs(*destination) {
		return errors.New("invalid offline key command arguments")
	}
	var err error
	switch args[0] {
	case "secret-key-init":
		err = secrets.InitializeIdentity(*destination)
	case "pki-ca-init", "pki-request", "pki-root-init", "pki-intermediate-request":
		if !filepath.IsAbs(recipient) {
			return errors.New("recipient file must be absolute")
		}
		switch args[0] {
		case "pki-ca-init":
			err = auditedPKI(ctx, auditDir, "ca", authority, identity, request, *destination, recipient)
		case "pki-root-init":
			err = auditedPKI(ctx, auditDir, "root", authority, identity, request, *destination, recipient)
		case "pki-intermediate-request":
			// Runs on the appliance; the key is sealed to the appliance's recipient.
			err = pki.CreateIntermediateRequest(*destination, recipient)
		default:
			err = pki.CreateRequest(*destination, recipient)
		}
	case "pki-issue", "pki-intermediate-issue":
		if !filepath.IsAbs(authority) || !filepath.IsAbs(identity) || !filepath.IsAbs(request) {
			return errors.New("offline issuance paths must be absolute")
		}
		kind := "issue"
		if args[0] == "pki-intermediate-issue" {
			kind = "intermediate"
		}
		err = auditedPKI(ctx, auditDir, kind, authority, identity, request, *destination, recipient)
	default:
		return errors.New("invalid offline key command")
	}
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(struct {
		Created bool   `json:"created"`
		Kind    string `json:"kind"`
	}{true, args[0]})
}

func auditedPKI(ctx context.Context, dir, kind, authority, identity, request, destination, recipient string) (result error) {
	if !filepath.IsAbs(dir) {
		return errors.New("explicit initialized issuer --audit-dir required")
	}
	s, err := state.Open(ctx, dir)
	if err != nil {
		return errors.New("issuer audit state unavailable")
	}
	defer func() { result = errors.Join(result, s.Close()) }()
	return s.AuditedPKI(ctx, kind, authority, identity, request, destination, recipient)
}
