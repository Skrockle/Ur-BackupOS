// urbackupos-host is the narrow privileged helper for the name, time zone and
// time servers of the appliance. It runs only hostnamectl, timedatectl and
// systemctl with fixed arguments and never sets the clock.
//
//	urbackupos-host handle   (one request of the server)
//	urbackupos-host restore  (at system start, before chronyd)
package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"ur-backupos/internal/hostsetup"
	"ur-backupos/internal/identifiers"
	"ur-backupos/internal/spool"
	"ur-backupos/internal/strictjson"
)

type layout struct{ spool, saved, sources string }

var appliance = layout{
	spool:   "/var/lib/urbackupos-host",
	saved:   "/srv/ubos/system/host.json",
	sources: "/etc/chrony.d/ubos.sources",
}

type request struct {
	Actor string          `json:"actor"`
	Setup hostsetup.Setup `json:"setup"`
}

type status struct {
	Actor string          `json:"actor,omitempty"`
	State string          `json:"state"` // default | saved | failed
	Setup hostsetup.Setup `json:"setup"` // what is in force
	At    time.Time       `json:"at"`
	Error string          `json:"error,omitempty"`
}

type runner func(name string, args ...string) error

func command(name string, args ...string) error {
	path, ok := map[string]string{"hostnamectl": "/usr/bin/hostnamectl", "timedatectl": "/usr/bin/timedatectl", "systemctl": "/usr/bin/systemctl"}[name]
	if !ok {
		return errors.New("command not allowed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin", "LC_ALL=C"}
	return cmd.Run()
}

func main() { os.Exit(run(os.Args[1:], appliance, command, time.Now().UTC(), os.Stderr)) }

func readSaved(path string) (s hostsetup.Setup, saved bool, err error) {
	data, err := spool.Read(path, 4<<10)
	if errors.Is(err, os.ErrNotExist) {
		return hostsetup.Default(), false, nil
	}
	if err == nil {
		err = strictjson.Decode(data, &s)
	}
	if err == nil {
		s, err = hostsetup.Normalize(s)
	}
	if err != nil {
		return hostsetup.Default(), false, errors.New("saved setup unreadable, the default applies")
	}
	return s, true, nil
}

func run(args []string, l layout, r runner, now time.Time, stderr io.Writer) int {
	var st status
	var err error
	switch {
	case len(args) == 1 && args[0] == "handle":
		st, err = handle(l, r, stderr)
	case len(args) == 1 && args[0] == "restore":
		st, err = restore(l, r)
	default:
		fmt.Fprintln(stderr, "usage: urbackupos-host {handle|restore}")
		return 2
	}
	st.At = now
	if err != nil {
		st.State, st.Error = "failed", err.Error()
		fmt.Fprintln(stderr, "error:", err)
	}
	if spool.Write(filepath.Join(l.spool, "status.json"), st, 0o644) != nil {
		fmt.Fprintln(stderr, "error: status not written")
		return 1
	}
	if err != nil {
		return 1
	}
	return 0
}

// apply is safe to repeat: every step sets a value, none adds one.
func apply(s hostsetup.Setup, l layout, r runner) error {
	if writeText(l.sources, hostsetup.Sources(s)) != nil {
		return errors.New("time servers not written")
	}
	if r("hostnamectl", "--no-ask-password", "hostname", s.Name) != nil {
		return errors.New("name not set")
	}
	if r("timedatectl", "--no-ask-password", "set-timezone", s.Zone) != nil {
		return errors.New("time zone not set")
	}
	return nil
}

func restore(l layout, r runner) (status, error) {
	setup, saved, readErr := readSaved(l.saved)
	st := status{State: "default", Setup: setup}
	if saved {
		st.State = "saved"
	}
	if err := apply(setup, l, r); err != nil {
		return st, err
	}
	return st, readErr
}

func handle(l layout, r runner, stderr io.Writer) (st status, err error) {
	before, _, _ := readSaved(l.saved)
	st.Setup = before
	data, err := spool.Read(filepath.Join(l.spool, "request.json"), 4<<10)
	var req request
	if err != nil || strictjson.Decode(data, &req) != nil || !identifiers.Valid(req.Actor) {
		return st, errors.New("invalid request")
	}
	st.Actor = req.Actor
	fmt.Fprintf(stderr, "request by %s\n", req.Actor)
	setup, err := hostsetup.Normalize(req.Setup)
	if err != nil {
		return st, err
	}
	if err = apply(setup, l, r); err == nil && r("systemctl", "start", "urbackupos-time-sources.service") != nil {
		err = errors.New("time servers not loaded")
	}
	if err == nil && spool.Write(l.saved, setup, 0o600) != nil {
		err = errors.New("setup not saved")
	}
	if err != nil {
		if apply(before, l, r) != nil || r("systemctl", "start", "urbackupos-time-sources.service") != nil {
			return st, fmt.Errorf("%w, setup before not restored", err)
		}
		return st, err
	}
	st.State, st.Setup = "saved", setup
	return st, nil
}

// writeText replaces a file in a directory only root may write.
func writeText(path, text string) error {
	tmp := path + "." + rand.Text()
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, err = f.WriteString(text)
	if chmodErr := f.Chmod(0o644); err == nil {
		err = chmodErr
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}
