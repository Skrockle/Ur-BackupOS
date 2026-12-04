// urbackupos-storage is the narrow privileged helper for data-slot
// provisioning. It runs only fixed commands with fixed absolute paths and
// takes typed JSON from a regular file. Usage:
//
//	urbackupos-storage plan  request.json   (read-only)
//	urbackupos-storage apply request.json   (writes; needs the plan digest)
//	urbackupos-storage persist request.json (crypttab/fstab for provisioned slots)
//	urbackupos-storage release request.json (unmount/close slots; service must be stopped)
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
	"time"

	"ur-backupos/internal/storageprov"
	"ur-backupos/internal/strictjson"
)

type request struct {
	Targets []storageprov.Target `json:"targets"`
	storageprov.Confirmation
}

// allowed maps the only command names the logic may use to absolute paths.
var allowed = map[string]string{
	"lsblk":      "/usr/bin/lsblk",
	"cryptsetup": "/usr/sbin/cryptsetup",
	"mkfs.xfs":   "/usr/sbin/mkfs.xfs",
	"mkdir":      "/usr/bin/mkdir",
	"mount":      "/usr/bin/mount",
	"umount":     "/usr/bin/umount",
	"systemctl":  "/usr/bin/systemctl",
}

type runner struct{}

func (runner) Run(ctx context.Context, stdin []byte, name string, args ...string) ([]byte, error) {
	path, ok := allowed[name]
	if !ok {
		return nil, errors.New("command not allowed")
	}
	cctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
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

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) != 2 || (args[0] != "plan" && args[0] != "apply" && args[0] != "persist" && args[0] != "release") {
		fmt.Fprintln(stderr, "usage: urbackupos-storage {plan|apply|persist|release} request.json")
		return 2
	}
	info, err := os.Stat(args[1])
	if err != nil || !info.Mode().IsRegular() || info.Size() > 1<<16 {
		fmt.Fprintln(stderr, "request must be a regular file up to 64 KiB")
		return 1
	}
	data, err := os.ReadFile(args[1])
	if err != nil {
		fmt.Fprintln(stderr, "request unreadable")
		return 1
	}
	var req request
	if err := strictjson.Decode(data, &req); err != nil {
		fmt.Fprintln(stderr, "invalid request:", err)
		return 1
	}
	ctx := context.Background()
	var result any
	if args[0] == "release" {
		if err := storageprov.Release(ctx, runner{}, req.Targets, req.MountRoot); err != nil {
			fmt.Fprintln(stderr, "error:", err)
			return 1
		}
		result = map[string]any{"released": len(req.Targets)}
	} else if args[0] == "persist" {
		cfg := storageprov.BootConfig{Crypttab: "/etc/crypttab", Fstab: "/etc/fstab", MountRoot: req.MountRoot, KeyDir: req.KeyDir}
		if err := storageprov.PersistBoot(ctx, runner{}, req.Targets, cfg); err != nil {
			fmt.Fprintln(stderr, "error:", err)
			return 1
		}
		result = map[string]any{"persisted": len(req.Targets)}
	} else if args[0] == "plan" {
		devices, err := storageprov.Observe(ctx, runner{})
		if err == nil {
			result, err = storageprov.BuildPlan(devices, req.Targets)
		}
		if err != nil {
			fmt.Fprintln(stderr, "error:", err)
			return 1
		}
	} else {
		plan, err := storageprov.Apply(ctx, runner{}, req.Targets, req.Confirmation)
		if err != nil {
			fmt.Fprintln(stderr, "error:", err)
			return 1
		}
		result = plan
	}
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(result)
	return 0
}
