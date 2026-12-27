// urbackupos-pool-source is the narrow privileged helper that creates bucket,
// quota, policy and user of one source on the pool.
//
//	urbackupos-pool-source handle spool-dir endpoint ca-file key-file
//
// The request is written by the unprivileged server into the private spool
// directory. The helper derives all names itself, uses the engine key only it
// can read and returns the new S3 keys encrypted to the vault recipient.
// Rationale: docs/architecture/2026-12-27-pool-web-setup.md.
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"ur-backupos/internal/poolsource"
	"ur-backupos/internal/rustfsiam"
)

func main() { os.Exit(run(os.Args[1:], os.Stderr)) }

func cleanAbs(paths ...string) bool {
	for _, p := range paths {
		if !filepath.IsAbs(p) || filepath.Clean(p) != p {
			return false
		}
	}
	return true
}

func run(args []string, stderr io.Writer) int {
	if len(args) != 5 || args[0] != "handle" || !cleanAbs(args[1], args[3], args[4]) {
		fmt.Fprintln(stderr, "usage: urbackupos-pool-source handle spool-dir endpoint ca-file key-file")
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	h := poolsource.Helper{Dir: args[1], Endpoint: args[2], CAPath: args[3], Log: stderr, Connect: func() (rustfsiam.Provisioner, error) {
		access, secret, err := rustfsiam.ReadKeyFile(args[4])
		if err != nil {
			return rustfsiam.Provisioner{}, err
		}
		admin, err := rustfsiam.NewAdmin(args[2], args[3], access, secret, nil)
		return rustfsiam.Provisioner{Admin: admin, MaintenanceAccess: access, MaintenanceSecret: secret}, err
	}}
	if !h.Handle(ctx) {
		return 1
	}
	return 0
}
