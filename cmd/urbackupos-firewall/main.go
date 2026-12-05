// urbackupos-firewall is the narrow privileged helper for the admin console
// firewall policy. It runs only firewall-cmd with a fixed absolute path.
//
//	urbackupos-firewall handle request.json status.json
//
// The request is written by the unprivileged server into a private spool
// directory; this helper validates it again, runs it and writes the status.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"syscall"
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
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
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

func writeStatus(path string, s status) error {
	data, _ := json.Marshal(s)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func run(args []string, r firewallprov.Runner, stderr io.Writer) int {
	if len(args) != 3 || args[0] != "handle" {
		fmt.Fprintln(stderr, "usage: urbackupos-firewall handle request.json status.json")
		return 2
	}
	now := time.Now().UTC()
	req, err := readRequest(args[1])
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		_ = writeStatus(args[2], status{State: "failed", At: now, Error: err.Error()})
		return 1
	}
	st := status{Policy: req.Policy, Digest: req.Digest, At: now}
	ctx := context.Background()
	switch req.Action {
	case "apply":
		_, err = firewallprov.Apply(ctx, r, req.Policy, req.Digest)
		exp := now.Add(firewallprov.TrialSeconds * time.Second)
		st.State, st.ExpiresAt = "trial", &exp
	case "confirm":
		_, err = firewallprov.Confirm(ctx, r, req.Policy, req.Digest)
		st.State = "confirmed"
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
