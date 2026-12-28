//go:build linux

// urbackupos-console is the emergency menu on the screen and the serial port
// of the appliance. It takes the place of a login prompt that nobody can use:
// there is no shell and no free command here, only fixed choices.
//
// Reading the state, DHCP, restart and power off are open to whoever stands at
// the device, who could pull the plug as well. Everything that gives access
// needs the recovery key from the first start.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/netip"
	"os"
	"os/exec"
	"os/signal"
	"os/user"
	"strconv"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"ur-backupos/internal/server"
)

// exitNoTerminal tells systemd not to try again (RestartPreventExitStatus).
const exitNoTerminal = 3

func main() {
	if _, err := unix.IoctlGetTermios(0, unix.TCGETS); err != nil {
		os.Exit(exitNoTerminal)
	}
	signal.Ignore(syscall.SIGINT, syscall.SIGQUIT, syscall.SIGTSTP)
	m := menu{
		in: bufio.NewReaderSize(os.Stdin, 4096), out: os.Stdout,
		files: files{
			recipient:   "/srv/ubos/rescue/recipient.txt",
			config:      "/srv/ubos/server/server.json",
			serverDir:   "/srv/ubos/server",
			unconfirmed: "/srv/ubos/server/recovery-unconfirmed",
			setup:       "/run/urbackupos-console/setup.env",
			hostname:    "/proc/sys/kernel/hostname",
			full:        "/srv/ubos/server/state/ledger-full",
		},
		systemctl: systemctl, rescue: rescue, addresses: server.SystemAddresses, pause: time.Sleep,
	}
	for m.round() {
	}
}

func systemctl(args ...string) (string, error) {
	// Stopping the server waits for its own time limit.
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/systemctl", args...)
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin", "LC_ALL=C"}
	var out bytes.Buffer
	cmd.Stdout = &out
	err := cmd.Run()
	return out.String(), err
}

type rescued struct {
	Password       string   `json:"password"`
	Administrators []string `json:"administrators"`
}

// rescue runs the reset with the rights of the server user: only that user may
// touch the state.
func rescue(id string) (rescued, error) {
	var out rescued
	owner, err := user.Lookup("urbackupos")
	if err != nil {
		return out, err
	}
	uid, uidErr := strconv.ParseUint(owner.Uid, 10, 32)
	gid, gidErr := strconv.ParseUint(owner.Gid, 10, 32)
	if uidErr != nil || gidErr != nil || uid == 0 {
		return out, errors.New("service user unusable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/libexec/urbackupos/urbackupos-server", "administrator-rescue", "--config", "/srv/ubos/server/server.json", "--id", id)
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin", "LC_ALL=C"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid)}}
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return out, err
	}
	if err = cmd.Start(); err != nil {
		return out, err
	}
	decodeErr := json.NewDecoder(io.LimitReader(pipe, 8<<10)).Decode(&out)
	_, _ = io.Copy(io.Discard, pipe)
	return out, errors.Join(cmd.Wait(), decodeErr)
}

func privateAddresses(all []netip.Addr) (out []netip.Addr) {
	for _, a := range all {
		if a.Is4() && a.IsPrivate() {
			out = append(out, a)
		}
	}
	return out
}
