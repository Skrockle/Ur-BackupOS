// urbackupos-firewall is the narrow privileged helper for the admin console
// firewall policy. It runs only firewall-cmd with a fixed absolute path.
//
//	urbackupos-firewall handle request.json status.json trial.json port
//
// The request is written by the unprivileged server into a private spool
// directory; this helper validates it again, runs it and writes the status.
// The spool directory belongs to the unprivileged server, so every file
// operation there refuses symlinks and special files. The trial record lives
// in a root-only directory and is what confirm trusts, never the status file.
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"time"

	"ur-backupos/internal/firewallprov"
	"ur-backupos/internal/strictjson"
)

type request struct {
	Action string              `json:"action"` // apply | confirm
	Policy firewallprov.Policy `json:"policy"`
	Digest string              `json:"digest"`
}

type status struct {
	State     string              `json:"state"` // trial | confirmed | failed
	Policy    firewallprov.Policy `json:"policy"`
	Digest    string              `json:"digest"`
	At        time.Time           `json:"at"`
	ExpiresAt *time.Time          `json:"expires_at,omitempty"`
	Error     string              `json:"error,omitempty"`
}

type runner struct{}

func (runner) Run(ctx context.Context, stdin []byte, name string, args ...string) ([]byte, error) {
	if name != "firewall-cmd" {
		return nil, errors.New("command not allowed")
	}
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, "/usr/bin/firewall-cmd", args...)
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LC_ALL=C"}
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func main() { os.Exit(run(os.Args[1:], runner{}, os.Stderr)) }

func readRequest(path string) (request, error) {
	var req request
	f, err := os.OpenFile(path, os.O_RDONLY|oNoFollow, 0)
	if err != nil {
		return req, errors.New("request unreadable")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 4<<10 {
		return req, errors.New("request must be a regular file up to 4 KiB")
	}
	data, err := io.ReadAll(io.LimitReader(f, 4<<10))
	if err != nil || strictjson.Decode(data, &req) != nil {
		return req, errors.New("invalid request")
	}
	return req, nil
}

// writeFileSafely creates a new file exclusively under a random name, never
// following symlinks, and renames it over the target (rename replaces a
// symlink at the target instead of following it).
func writeFileSafely(path string, data []byte, mode os.FileMode) error {
	suffix := make([]byte, 8)
	if _, err := rand.Read(suffix); err != nil {
		return err
	}
	tmp := path + "." + hex.EncodeToString(suffix) + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL|oNoFollow, mode)
	if err != nil {
		return err
	}
	if _, err = f.Write(data); err == nil {
		err = f.Close()
	} else {
		f.Close()
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

func writeStatus(path string, s status) error {
	data, _ := json.Marshal(s)
	return writeFileSafely(path, data, 0o644)
}

// trialOK says whether an unexpired trial of exactly this plan is on record.
func trialOK(path, digest string, now time.Time) bool {
	f, err := os.OpenFile(path, os.O_RDONLY|oNoFollow, 0)
	if err != nil {
		return false
	}
	defer f.Close()
	var st status
	data, err := io.ReadAll(io.LimitReader(f, 4<<10))
	if err != nil || strictjson.Decode(data, &st) != nil {
		return false
	}
	return st.State == "trial" && st.Digest == digest && st.ExpiresAt != nil && now.Before(*st.ExpiresAt)
}

func run(args []string, r firewallprov.Runner, stderr io.Writer) int {
	if len(args) != 5 || args[0] != "handle" {
		fmt.Fprintln(stderr, "usage: urbackupos-firewall handle request.json status.json trial.json port")
		return 2
	}
	port, perr := strconv.Atoi(args[4])
	if perr != nil {
		fmt.Fprintln(stderr, "invalid port")
		return 2
	}
	trial := args[3]
	now := time.Now().UTC()
	req, err := readRequest(args[1])
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		_ = writeStatus(args[2], status{State: "failed", At: now, Error: err.Error()})
		return 1
	}
	st := status{Policy: req.Policy, Digest: req.Digest, At: now}
	ctx := context.Background()
	if req.Policy.Port != port {
		err = errors.New("port is not the console port")
	}
	switch {
	case err != nil:
	case req.Action == "apply":
		var already bool
		_, already, err = firewallprov.Apply(ctx, r, req.Policy, req.Digest)
		exp := now.Add(firewallprov.TrialSeconds * time.Second)
		st.State, st.ExpiresAt = "trial", &exp
		if err == nil && already {
			// Everything is permanent already: nothing is on a timer.
			st.State, st.ExpiresAt = "confirmed", nil
		} else if err == nil {
			data, _ := json.Marshal(st)
			err = writeFileSafely(trial, data, 0o600)
		}
	case req.Action == "confirm":
		if !trialOK(trial, req.Digest, now) {
			err = errors.New("no running test for this plan")
			break
		}
		_, err = firewallprov.Confirm(ctx, r, req.Policy, req.Digest)
		st.State = "confirmed"
		if err == nil {
			_ = os.Remove(trial)
		}
	default:
		err = errors.New("unknown action")
	}
	if err != nil {
		st.State, st.ExpiresAt, st.Error = "failed", nil, err.Error()
		fmt.Fprintln(stderr, "error:", err)
		_ = writeStatus(args[2], st)
		return 1
	}
	if err := writeStatus(args[2], st); err != nil {
		fmt.Fprintln(stderr, "error: status not written")
		return 1
	}
	return 0
}
