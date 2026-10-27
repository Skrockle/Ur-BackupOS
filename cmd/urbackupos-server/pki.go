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
)

func runPKI(ctx context.Context, args []string, out io.Writer) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	destination := flags.String("out", "", "new absolute private bundle directory")
	var recipient, authority, identity, request string
	if args[0] == "pki-ca-init" || args[0] == "pki-request" {
		flags.StringVar(&recipient, "recipient", "", "absolute X25519 recipient file")
	}
	if args[0] == "pki-issue" {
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
	case "pki-ca-init", "pki-request":
		if !filepath.IsAbs(recipient) {
			return errors.New("recipient file must be absolute")
		}
		if args[0] == "pki-ca-init" {
			err = pki.InitializeAuthority(*destination, recipient)
		} else {
			err = pki.CreateRequest(*destination, recipient)
		}
	case "pki-issue":
		if !filepath.IsAbs(authority) || !filepath.IsAbs(identity) || !filepath.IsAbs(request) {
			return errors.New("offline issuance paths must be absolute")
		}
		err = pki.Issue(authority, identity, request, *destination)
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
