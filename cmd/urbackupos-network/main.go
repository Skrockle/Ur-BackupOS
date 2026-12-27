// urbackupos-network is the narrow privileged helper for the address of the
// appliance. It runs only busctl and nmcli with fixed absolute paths.
//
//	urbackupos-network handle   (one request of the server)
//	urbackupos-network restore  (before NetworkManager at system start)
//
// The server writes the request into its private spool directory; this helper
// validates it again. The spool belongs to the unprivileged server, so every
// file operation there refuses symlinks and special files. The trial record
// and the saved setup live in root-only directories and are what the helper
// trusts, never the status file.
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
	"path/filepath"
	"time"

	"ur-backupos/internal/identifiers"
	"ur-backupos/internal/networkprov"
	"ur-backupos/internal/strictjson"
)

// layout holds the fixed paths; tests replace them.
type layout struct {
	spool, trial, saved, profiles, classNet string
}

var appliance = layout{
	spool:    "/var/lib/urbackupos-network",
	trial:    "/run/urbackupos-network/trial.json",
	saved:    "/srv/ubos/system/network.json",
	profiles: "/run/NetworkManager/system-connections",
	classNet: "/sys/class/net",
}

type request struct {
	Action string             `json:"action"` // apply | confirm | revert
	Actor  string             `json:"actor"`
	Config networkprov.Config `json:"config"`
	Digest string             `json:"digest"`
}

type status struct {
	Actor     string              `json:"actor,omitempty"` // who asked for it
	State     string              `json:"state"`           // default | saved | trial | reverted | failed
	Config    networkprov.Config  `json:"config"`
	Digest    string              `json:"digest"`
	Address   string              `json:"address,omitempty"`
	At        time.Time           `json:"at"`
	ExpiresAt *time.Time          `json:"expires_at,omitempty"`
	Saved     *networkprov.Config `json:"saved,omitempty"`
	Error     string              `json:"error,omitempty"`
}

type trialRecord struct {
	Trial     networkprov.Trial `json:"trial"`
	Digest    string            `json:"digest"`
	ExpiresAt time.Time         `json:"expires_at"`
}

type runner struct{}

func (runner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	paths := map[string]string{"busctl": "/usr/bin/busctl", "nmcli": "/usr/bin/nmcli"}
	path, ok := paths[name]
	if !ok {
		return nil, errors.New("command not allowed")
	}
	limit, cancel := context.WithTimeout(ctx, 50*time.Second)
	defer cancel()
	cmd := exec.CommandContext(limit, path, args...)
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin", "LC_ALL=C"}
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	if out.Len() > 64<<10 {
		return nil, errors.New("answer too long")
	}
	return out.Bytes(), nil
}

func main() { os.Exit(run(os.Args[1:], appliance, runner{}, time.Now().UTC(), os.Stderr)) }

func readFile(path string, limit int64) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|oNoFollow, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return nil, errors.New("not a small regular file")
	}
	return io.ReadAll(io.LimitReader(f, limit))
}

// writeFile creates a new file exclusively under a random name and renames it
// over the target, so a symlink at the target is replaced, not followed.
func writeFile(path string, value any, mode os.FileMode) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	suffix := make([]byte, 8)
	if _, err = rand.Read(suffix); err != nil {
		return err
	}
	tmp := path + "." + hex.EncodeToString(suffix) + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL|oNoFollow, mode)
	if err != nil {
		return err
	}
	_, err = f.Write(append(data, '\n'))
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

// readSaved returns nil without a saved setup and an error for a broken one.
func readSaved(path string) (*networkprov.Config, error) {
	data, err := readFile(path, 4<<10)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	var cfg networkprov.Config
	if err != nil || strictjson.Decode(data, &cfg) != nil {
		return nil, errors.New("saved network setup unreadable")
	}
	if cfg, err = networkprov.Normalize(cfg); err != nil {
		return nil, errors.New("saved network setup invalid")
	}
	return &cfg, nil
}

func run(args []string, l layout, r networkprov.Runner, now time.Time, stderr io.Writer) int {
	var st status
	var err error
	switch {
	case len(args) == 1 && args[0] == "handle":
		st, err = handle(l, r, now, stderr)
	case len(args) == 1 && args[0] == "restore":
		st, err = restore(l)
	default:
		fmt.Fprintln(stderr, "usage: urbackupos-network {handle|restore}")
		return 2
	}
	st.At = now
	if st.Saved == nil {
		st.Saved, _ = readSaved(l.saved)
	}
	if err != nil {
		st.State, st.ExpiresAt, st.Error = "failed", nil, err.Error()
		fmt.Fprintln(stderr, "error:", err)
	}
	if writeErr := writeFile(filepath.Join(l.spool, "status.json"), st, 0o644); writeErr != nil {
		fmt.Fprintln(stderr, "error: status not written")
		return 1
	}
	if err != nil {
		return 1
	}
	return 0
}

// restore puts the saved setup in place before NetworkManager starts. Without
// one, or with a broken one, NetworkManager falls back to DHCP.
func restore(l layout) (status, error) {
	saved, err := readSaved(l.saved)
	if err != nil {
		return status{}, err
	}
	if saved == nil {
		return status{State: "default"}, nil
	}
	if err = os.MkdirAll(l.profiles, 0o700); err != nil {
		return status{}, errors.New("network profile directory unavailable")
	}
	if _, err = networkprov.WriteProfile(l.profiles, *saved); err != nil {
		return status{}, err
	}
	return status{State: "saved", Config: *saved, Digest: networkprov.Digest(*saved), Saved: saved}, nil
}

func handle(l layout, r networkprov.Runner, now time.Time, stderr io.Writer) (st status, err error) {
	ctx := context.Background()
	data, err := readFile(filepath.Join(l.spool, "request.json"), 4<<10)
	var req request
	defer func() {
		if identifiers.Valid(req.Actor) {
			st.Actor = req.Actor
		}
	}()
	if err != nil || strictjson.Decode(data, &req) != nil || !identifiers.Valid(req.Actor) {
		return status{}, errors.New("invalid request")
	}
	fmt.Fprintf(stderr, "request: %s by %s\n", req.Action, req.Actor)
	record, trialErr := readTrial(l.trial, now)
	switch req.Action {
	case "apply":
		cfg, err := networkprov.Normalize(req.Config)
		if err != nil {
			return status{}, err
		}
		st := status{Config: cfg, Digest: networkprov.Digest(cfg)}
		if st.Digest != req.Digest {
			return st, errors.New("digest does not match")
		}
		if trialErr == nil {
			return st, errors.New("another network change is still on trial")
		}
		// Physical interfaces have a device link; bridges and tunnels do not.
		if _, err = os.Stat(filepath.Join(l.classNet, cfg.Interface, "device")); err != nil {
			return st, errors.New("not a physical network interface")
		}
		if err = os.MkdirAll(l.profiles, 0o700); err != nil {
			return st, errors.New("network profile directory unavailable")
		}
		trial, err := networkprov.Start(ctx, r, l.profiles, cfg)
		if err != nil {
			return st, err
		}
		// A little earlier than NetworkManager, whose clock already runs.
		expires := time.Now().UTC().Add((networkprov.TrialSeconds - 3) * time.Second)
		if err = writeFile(l.trial, trialRecord{Trial: trial, Digest: st.Digest, ExpiresAt: expires}, 0o600); err != nil {
			_ = networkprov.Revert(ctx, r, l.profiles, trial)
			return st, errors.New("trial record not written")
		}
		st.State, st.ExpiresAt, st.Address = "trial", &expires, trial.Address
		return st, nil
	case "confirm", "revert":
		if trialErr != nil || record.Digest != req.Digest {
			return status{Config: req.Config, Digest: req.Digest}, errors.New("no running trial for this setup")
		}
		st := status{Config: record.Trial.Config, Digest: record.Digest, Address: record.Trial.Address}
		_ = os.Remove(l.trial)
		if req.Action == "revert" {
			st.State, st.Address = "reverted", ""
			return st, networkprov.Revert(ctx, r, l.profiles, record.Trial)
		}
		if err = networkprov.Confirm(ctx, r, l.profiles, record.Trial); err != nil {
			return st, err
		}
		if err = writeFile(l.saved, record.Trial.Config, 0o600); err != nil {
			return st, errors.New("the new address is active but not saved; it is gone after a restart")
		}
		st.State, st.Saved = "saved", &st.Config
		return st, nil
	}
	return status{}, errors.New("unknown action")
}

func readTrial(path string, now time.Time) (trialRecord, error) {
	var record trialRecord
	data, err := readFile(path, 4<<10)
	if err != nil || strictjson.Decode(data, &record) != nil || !now.Before(record.ExpiresAt) {
		return trialRecord{}, errors.New("no running trial")
	}
	return record, nil
}
