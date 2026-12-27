//go:build linux

// urbackupos-disks is the narrow root helper that asks every disk for its own
// state (docs/architecture/2026-12-27-disk-health.md). It takes no request and
// no argument, changes nothing on a disk and does not wake a sleeping one.
package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"time"

	"ur-backupos/internal/diskhealth"
	"ur-backupos/internal/spool"
	"ur-backupos/internal/storageprov"
)

const (
	// smartctl leaves with this number when the disk sleeps. Its own numbers
	// are sums of bits and never have all of them set.
	asleep    = 255
	maxReport = 1 << 20
	diskLimit = 30 * time.Second
)

// Only these answer SMART. Virtual, mapped and loop devices do not.
var diskName = regexp.MustCompile(`^(sd[a-z]{1,3}|nvme[0-9]{1,3}n[0-9]{1,3})$`)

type helper struct {
	file    string
	observe func(context.Context) ([]storageprov.Device, error)
	// ask returns the report of smartctl and its exit number.
	ask func(ctx context.Context, device string) ([]byte, int, error)
	now func() time.Time
}

func main() {
	if len(os.Args) != 1 {
		fmt.Fprintln(os.Stderr, "usage: urbackupos-disks")
		os.Exit(2)
	}
	h := helper{diskhealth.StatusFile, func(ctx context.Context) ([]storageprov.Device, error) {
		return storageprov.Observe(ctx, lsblk{})
	}, smartctl, func() time.Time { return time.Now().UTC() }}
	os.Exit(h.run(context.Background(), os.Stderr))
}

func (h helper) run(ctx context.Context, stderr io.Writer) int {
	devices, err := h.observe(ctx)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	before, _ := diskhealth.Read(h.file, h.now())
	status := diskhealth.Status{Disks: []diskhealth.Disk{}}
	for _, d := range devices {
		if d.Type != "disk" || !diskName.MatchString(d.Name) {
			continue
		}
		status.Disks = append(status.Disks, h.disk(ctx, d, before, stderr))
	}
	status.At = h.now()
	if err = spool.Write(h.file, status, 0o644); err != nil {
		fmt.Fprintln(stderr, "error: status not written")
		return 1
	}
	return 0
}

func (h helper) disk(ctx context.Context, d storageprov.Device, before diskhealth.Status, stderr io.Writer) diskhealth.Disk {
	known := diskhealth.Disk{Serial: d.Serial, System: holds(d, "/")}
	ctx, cancel := context.WithTimeout(ctx, diskLimit)
	defer cancel()
	report, code, err := h.ask(ctx, "/dev/"+d.Name)
	if err == nil && code == asleep {
		for _, b := range before.Disks {
			if d.Serial != "" && b.Serial == d.Serial {
				known = b
			}
		}
		known.Asleep = true
		return known
	}
	if err == nil {
		var read diskhealth.Disk
		if read, err = diskhealth.Parse(report, h.now()); err == nil {
			read.Serial, read.System = known.Serial, known.System
			return read
		}
	}
	fmt.Fprintf(stderr, "disk %s: %v\n", d.Name, err)
	return known
}

func holds(d storageprov.Device, mount string) bool {
	return slices.Contains(d.Mounts, mount) || slices.ContainsFunc(d.Children, func(c storageprov.Device) bool { return holds(c, mount) })
}

type lsblk struct{}

func (lsblk) Run(ctx context.Context, _ []byte, name string, args ...string) ([]byte, error) {
	if name != "lsblk" {
		return nil, errors.New("command not allowed")
	}
	ctx, cancel := context.WithTimeout(ctx, diskLimit)
	defer cancel()
	out, _, err := output(exec.CommandContext(ctx, "/usr/bin/lsblk", args...))
	return out, err
}

// smartctl only reads: identity, verdict and values. It never starts a test
// and never switches anything on.
func smartctl(ctx context.Context, device string) ([]byte, int, error) {
	out, code, err := output(exec.CommandContext(ctx, "/usr/sbin/smartctl", "--json=c", fmt.Sprintf("--nocheck=standby,%d", asleep), "--info", "--health", "--attributes", device))
	var exit *exec.ExitError
	if errors.As(err, &exit) && code >= 0 && ctx.Err() == nil {
		err = nil // the number carries what the disk said, the report the rest
	}
	return out, code, err
}

func output(cmd *exec.Cmd) ([]byte, int, error) {
	out := &limited{}
	cmd.Env, cmd.Stdout, cmd.WaitDelay = []string{"PATH=/usr/sbin:/usr/bin", "LC_ALL=C"}, out, 5*time.Second
	err := cmd.Run()
	code := -1
	if cmd.ProcessState != nil {
		code = cmd.ProcessState.ExitCode()
	}
	return out.Bytes(), code, err
}

type limited struct{ bytes.Buffer }

func (l *limited) Write(p []byte) (int, error) {
	if l.Len()+len(p) > maxReport {
		return 0, errors.New("answer is too large")
	}
	return l.Buffer.Write(p)
}
