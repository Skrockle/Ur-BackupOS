//go:build linux

// urbackupos-sysupdate is the root helper for appliance updates.
//
//	urbackupos-sysupdate handle   one request of the console
//	urbackupos-sysupdate boot     before the server starts, on every boot
//	urbackupos-sysupdate settle   after the server started, on every boot
//	urbackupos-sysupdate loader   after settle: shim and GRUB on the EFI partition
//
// It trusts nothing from the console: it verifies the package itself, finds the
// slot itself and takes no path, device or address. State files belong to the
// server user, so everything that opens them runs as that user ("state …").
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"ur-backupos/internal/efiboot"
	"ur-backupos/internal/slotdisk"
	"ur-backupos/internal/sysupdate"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Stdout, os.Stderr))
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) >= 2 && args[0] == "state" {
		if err := stateCommand(ctx, args[1:], stdout); err != nil {
			fmt.Fprintln(stderr, "error:", err)
			return 1
		}
		return 0
	}
	if len(args) != 1 {
		fmt.Fprintln(stderr, "usage: urbackupos-sysupdate handle|boot|settle|loader")
		return 2
	}
	h, err := system(stderr)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	switch args[0] {
	case "handle":
		err = h.handle(ctx)
	case "boot":
		// Never keeps the server from starting; jobs stay closed on doubt.
		if err = errors.Join(h.noteLoader(), h.boot(ctx)); err != nil {
			fmt.Fprintln(stderr, "error:", err)
		}
		return 0
	case "settle":
		err = h.settle(ctx)
	case "loader":
		// A known reason is on the update page. The unit does not fail for it,
		// or such an appliance would never count as healthy.
		var known *loaderError
		if err = h.renewLoader(ctx); errors.As(err, &known) {
			fmt.Fprintln(stderr, "boot loader not renewed:", known.reason+":", err)
			return 0
		}
	default:
		fmt.Fprintln(stderr, "usage: urbackupos-sysupdate handle|boot|settle|loader")
		return 2
	}
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	return 0
}

func system(log io.Writer) (*helper, error) {
	id, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return nil, err
	}
	disk := slotdisk.New("/run/urbackupos-sysupdate/slot")
	h := &helper{
		spool: sysupdate.Directory, requests: sysupdate.Spool, own: "/srv/ubos/system/update", share: "/usr/share/urbackupos", plans: "/srv/ubos/server/plans",
		bootID: strings.TrimSpace(string(id)), now: func() time.Time { return time.Now().UTC() }, log: log,
		disk: disk, run: command, state: asServer, health: sysupdate.Console{Config: "/srv/ubos/server/server.json"},
		boots: loaderPaths{
			source: "/usr/lib/urbackupos/efi", esp: "/boot/efi", vars: efiboot.Vars{Dir: efiboot.Directory},
			partUUID: func() (string, error) { return espUUID("/boot/efi") },
		},
	}
	return h, h.connect()
}
