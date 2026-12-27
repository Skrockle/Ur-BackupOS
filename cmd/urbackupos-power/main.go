// urbackupos-power is the narrow privileged helper that restarts or powers off
// the appliance or restarts one of three services. It runs only systemctl with fixed arguments.
//
//	urbackupos-power handle   (one request of the server)
//
// The server drains its jobs first. This helper checks the request again and
// refuses while another root helper works, for example on a disk.
package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"ur-backupos/internal/hostpower"
	"ur-backupos/internal/spool"
	"ur-backupos/internal/strictjson"
)

const spoolDir = "/var/lib/urbackupos-power"

type host struct {
	spool, bootID string
	run           func(args ...string) (string, error)
}

func systemctl(args ...string) (string, error) {
	limit := 20 * time.Second
	if args[0] == "restart" { // stopping alone may take 90 seconds
		limit = 3 * time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/systemctl", args...)
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin", "LC_ALL=C"}
	var out bytes.Buffer
	cmd.Stdout = &out
	err := cmd.Run()
	return out.String(), err
}

func main() {
	boot, _ := os.ReadFile("/proc/sys/kernel/random/boot_id")
	os.Exit(run(os.Args[1:], host{spoolDir, strings.TrimSpace(string(boot)), systemctl}, time.Now().UTC(), os.Stderr))
}

func run(args []string, h host, now time.Time, stderr io.Writer) int {
	if len(args) != 1 || args[0] != "handle" {
		fmt.Fprintln(stderr, "usage: urbackupos-power handle")
		return 2
	}
	st := hostpower.Status{BootID: h.bootID, At: now, State: hostpower.Accepted}
	action, err := h.check(&st, now)
	if err == nil {
		fmt.Fprintf(stderr, "request: %s by %s\n", st.Action, st.Actor)
		// The status goes first: afterwards the system is on its way down.
		if err = h.write(st); err == nil {
			if unit := hostpower.Unit(st.Action); unit != "" {
				err = h.restart(unit, &st)
			} else if _, runErr := h.run("--no-block", action); runErr != nil {
				err = errors.New("the system did not accept the request")
			}
		}
	}
	if err == nil {
		return 0
	}
	fmt.Fprintln(stderr, "error:", err)
	st.State, st.Error = hostpower.Failed, err.Error()
	if h.write(st) != nil {
		fmt.Fprintln(stderr, "error: status not written")
	}
	return 1
}

// restart waits for the service: "restart" also succeeds when a condition of
// the unit keeps it from starting, so its state is asked for afterwards.
func (h host) restart(unit string, st *hostpower.Status) error {
	_, err := h.run("restart", unit)
	out, _ := h.run("is-active", unit)
	if err != nil || strings.TrimSpace(out) != "active" {
		return errors.New("the service did not start")
	}
	st.State = hostpower.Done
	return h.write(*st)
}

func (h host) write(st hostpower.Status) error {
	if spool.Write(filepath.Join(h.spool, "status.json"), st, 0o644) != nil {
		return errors.New("status not written")
	}
	return nil
}

func (h host) check(st *hostpower.Status, now time.Time) (string, error) {
	data, err := spool.Read(filepath.Join(h.spool, "request.json"), 4<<10)
	var req hostpower.Request
	if err != nil || strictjson.Decode(data, &req) != nil {
		return "", errors.New("invalid request")
	}
	if err = req.Check(h.bootID, now); err != nil {
		return "", err
	}
	st.Action, st.Actor = req.Action, req.Actor
	// is-active prints one state per unit and fails when none is active, so
	// only the answer counts.
	out, _ := h.run(append([]string{"is-active"}, hostpower.BusyUnits...)...)
	busy, known := hostpower.Busy(out)
	if !known {
		return "", errors.New("state of the system tasks unknown")
	}
	if busy {
		return "", errors.New(hostpower.BusyError)
	}
	if req.Action == hostpower.Off {
		return "poweroff", nil
	}
	return "reboot", nil
}
