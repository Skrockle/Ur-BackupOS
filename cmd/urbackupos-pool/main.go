// urbackupos-pool is the narrow privileged helper that creates the first data
// pool on empty disks or rebuilds the running pool on its current disks. It
// runs only fixed commands with fixed absolute paths.
//
//	urbackupos-pool handle request.json status.json service mount-root key-dir [recipient-file bundle-dir [pool-file [slot-list]]]
//
// With pool-file (appliance) the slots are recorded there instead of in
// /etc/crypttab and /etc/fstab; urbackupos-pool-open.service opens them at boot.
// Only a pool with a pool file may have another shape than eight disks with
// EC:2. slot-list is the public list of the slots; it is written before the
// result is reported, so nobody reads the result with the list of before.
//
// The request is written by the unprivileged server into a private spool
// directory. This helper reads it without following symlinks, observes the
// pool itself, requires the approved digest and the confirmation phrase, and
// writes the status after every step. Rationale: docs/architecture/2026-12-05-pool-reset.md
// and docs/architecture/2026-12-20-pool-create-rustfs.md.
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
	"strings"
	"time"

	"ur-backupos/internal/storageprov"
	"ur-backupos/internal/strictjson"
)

// ConfirmPhrase and CreatePhrase must be typed by the operator; they are
// checked here again.
const (
	ConfirmPhrase = "POOL LOESCHEN"
	CreatePhrase  = "POOL ANLEGEN"
)

type request struct {
	Action            string               `json:"action"` // reset | create
	Digest            string               `json:"digest"`
	Confirm           string               `json:"confirm"`
	Targets           []storageprov.Target `json:"targets,omitempty"` // create only: s0, s1, ... by serial
	storageprov.Shape                      // create only; absent for eight disks with EC:2
}

type status struct {
	State          string    `json:"state"` // running | done | failed
	Step           string    `json:"step"`  // the step at work, or where it stopped
	At             time.Time `json:"at"`
	Digest         string    `json:"digest"`
	BundleRequired bool      `json:"bundle_required"`
	Error          string    `json:"error,omitempty"`
	Action         string    `json:"action,omitempty"`
	Started        time.Time `json:"started,omitzero"`
	Disk           int       `json:"disk,omitempty"`  // finished disks
	Disks          int       `json:"disks,omitempty"` // of so many
}

var allowed = map[string]string{
	"lsblk":      "/usr/bin/lsblk",
	"cryptsetup": "/usr/sbin/cryptsetup",
	"mkfs.xfs":   "/usr/sbin/mkfs.xfs",
	"mkdir":      "/usr/bin/mkdir",
	"mount":      "/usr/bin/mount",
	"umount":     "/usr/bin/umount",
	"systemctl":  "/usr/bin/systemctl",
}

// awaitEngine is the last step on the appliance; measured were up to 14
// seconds after the start.
var awaitEngine = func(ctx context.Context) error {
	return storageprov.AwaitEngine(ctx, "https://127.0.0.1:9120", "/srv/ubos/rustfs-ca.pem", 2*time.Minute, time.Second)
}

type runner struct{}

func (runner) Run(ctx context.Context, stdin []byte, name string, args ...string) ([]byte, error) {
	path, ok := allowed[name]
	if !ok {
		return nil, errors.New("command not allowed")
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(cctx, path, args...)
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LC_ALL=C"}
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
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
	if err != nil || !info.Mode().IsRegular() || info.Size() > storageprov.MaxPoolRequest {
		return req, errors.New("request must be a regular file of a sensible size")
	}
	data, err := io.ReadAll(io.LimitReader(f, storageprov.MaxPoolRequest))
	if err != nil || strictjson.Decode(data, &req) != nil {
		return req, errors.New("invalid request")
	}
	return req, nil
}

// writeStatus creates the file exclusively under a random name and renames
// it over the target; the spool directory belongs to the unprivileged server.
func writeStatus(path string, s status) error {
	s.At = time.Now().UTC()
	data, _ := json.Marshal(s)
	suffix := make([]byte, 8)
	if _, err := rand.Read(suffix); err != nil {
		return err
	}
	tmp := path + "." + hex.EncodeToString(suffix) + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL|oNoFollow, 0o644)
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

func run(args []string, r storageprov.Runner, stderr io.Writer) int {
	if (len(args) != 6 && (len(args) < 8 || len(args) > 10)) || args[0] != "handle" {
		fmt.Fprintln(stderr, "usage: urbackupos-pool handle request.json status.json service mount-root key-dir [recipient-file bundle-dir [pool-file [slot-list]]]")
		return 2
	}
	statusPath := args[2]
	fail := func(step string, digest string, err error) int {
		fmt.Fprintln(stderr, "error:", err)
		_ = writeStatus(statusPath, status{State: "failed", Step: step, Digest: digest, Error: err.Error()})
		return 1
	}
	req, err := readRequest(args[1])
	if err != nil {
		return fail("none", "", err)
	}
	layout := req.Layout
	if layout == (storageprov.Layout{}) {
		layout = storageprov.StandardLayout()
	}
	reset := req.Action == "reset" && req.Confirm == ConfirmPhrase && len(req.Targets) == 0 && req.Layout == (storageprov.Layout{}) && len(req.Reserve) == 0
	create := req.Action == "create" && req.Confirm == CreatePhrase && layout.Check() == nil && len(req.Targets) == layout.Disks()
	if !reset && !create {
		return fail("none", req.Digest, errors.New("request is not an approved reset or create"))
	}
	var recipient, bundleOut, poolFile, slotList string
	if len(args) >= 9 {
		poolFile = args[8]
		if !filepath.IsAbs(poolFile) || filepath.Clean(poolFile) != poolFile {
			return fail("none", req.Digest, errors.New("pool file path must be clean and absolute"))
		}
	}
	if len(args) == 10 {
		slotList = args[9]
	}
	if len(args) >= 8 {
		raw, err := os.ReadFile(args[6])
		recipient = strings.TrimSpace(string(raw))
		if err != nil || !strings.HasPrefix(recipient, "age1") || len(recipient) > 200 || strings.ContainsAny(recipient, " \n") {
			return fail("none", req.Digest, errors.New("recipient file is not an age public key"))
		}
		bundleOut = filepath.Join(args[7], "ubos-pool-bundle-"+time.Now().UTC().Format("20060102-150405")+".age")
	}
	// Every step is reported as it begins. A lost report never stops the work.
	now := status{State: "running", Step: storageprov.StepCheck, Digest: req.Digest, Action: req.Action, Started: time.Now().UTC()}
	_ = writeStatus(statusPath, now)
	progress := func(step string, done, total int) {
		now.Step, now.Disk, now.Disks = step, done, total
		_ = writeStatus(statusPath, now)
	}
	var ready func(context.Context) error
	if poolFile != "" { // the appliance, where the engine is known
		ready = awaitEngine
	}
	var res storageprov.ResetResult
	if create {
		res, err = storageprov.Create(context.Background(), r, storageprov.CreateRequest{Targets: req.Targets, Shape: req.Shape, Digest: req.Digest, Service: args[3], MountRoot: args[4], KeyDir: args[5], Crypttab: "/etc/crypttab", Fstab: "/etc/fstab", PoolFile: poolFile, Recipient: recipient, BundleOut: bundleOut, Progress: progress, Ready: ready})
	} else {
		res, err = storageprov.Reset(context.Background(), r, storageprov.ResetRequest{Digest: req.Digest, Service: args[3], MountRoot: args[4], KeyDir: args[5], Crypttab: "/etc/crypttab", Fstab: "/etc/fstab", PoolFile: poolFile, Recipient: recipient, BundleOut: bundleOut, Progress: progress, Ready: ready})
	}
	if slotList != "" && res.Step != "none" {
		if perr := storageprov.PublishSlots(poolFile, slotList); perr != nil {
			fmt.Fprintln(stderr, "warning: slot list not published:", perr)
		}
	}
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		now.State, now.Error, now.BundleRequired = "failed", err.Error(), res.BundleRequired
		_ = writeStatus(statusPath, now)
		return 1
	}
	now.State, now.Step, now.BundleRequired = "done", res.Step, res.BundleRequired
	if writeStatus(statusPath, now) != nil {
		fmt.Fprintln(stderr, "error: status not written")
		return 1
	}
	return 0
}
