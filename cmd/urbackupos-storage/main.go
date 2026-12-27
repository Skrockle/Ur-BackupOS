// urbackupos-storage is the narrow privileged helper for data-slot
// provisioning. It runs only fixed commands with fixed absolute paths and
// takes typed JSON from a regular file. Usage:
//
//	urbackupos-storage plan  request.json   (read-only)
//	urbackupos-storage apply request.json   (writes; needs the plan digest)
//	urbackupos-storage persist request.json (crypttab/fstab for provisioned slots)
//	urbackupos-storage release request.json (unmount/close slots; service must be stopped)
//	urbackupos-storage rotate request.json  (new key per slot; create a new bundle afterwards)
//	urbackupos-storage bundle request.json  (encrypted LUKS header + key bundle for the slots)
//	urbackupos-storage bundle-verify request.json
//	urbackupos-storage bundle-extract request.json (headers/keys into a new private directory)
//	urbackupos-storage rustfs-init DIR CA-OUT (loopback credentials + TLS for rustfs.service, once)
//	urbackupos-storage rustfs-run DIR MOUNT-ROOT ARGS... (exec the pinned engine with the credentials from DIR)
//	urbackupos-storage pool-open POOL-FILE KEY-DIR MOUNT-ROOT SLOT-LIST (boot: open and mount the slots, one at a time)
//	urbackupos-storage pool-slots POOL-FILE SLOT-LIST (public list of the slots for the display, no keys)
//	urbackupos-storage pool-ready MOUNT-ROOT (exit 0 when the engine may start on these slots)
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
	"strings"
	"time"

	"ur-backupos/internal/secrets"
	"ur-backupos/internal/storageprov"
	"ur-backupos/internal/strictjson"
)

type request struct {
	Recipient    string               `json:"recipient"`
	Out          string               `json:"out"`
	Bundle       string               `json:"bundle"`
	IdentityFile string               `json:"identity_file"`
	Dest         string               `json:"dest"`
	Targets      []storageprov.Target `json:"targets"`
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
	if len(args) == 3 && args[0] == "pool-slots" {
		if err := storageprov.PublishSlots(args[1], args[2]); err != nil {
			fmt.Fprintln(stderr, "error:", err)
			return 1
		}
		return 0
	}
	if len(args) == 5 && args[0] == "pool-open" {
		// Before the first disk opens, so that a missing one has a name. The
		// list is for the display only and never keeps the pool closed.
		if err := storageprov.PublishSlots(args[1], args[4]); err != nil {
			fmt.Fprintln(stderr, "warning: slot list:", err)
		}
		ctx := context.Background()
		res, err := storageprov.StartPool(ctx, runner{}, storageprov.HostSlots{}, args[1], args[2], args[3], storageprov.PoolStart{Grace: time.Minute, Step: 10 * time.Second})
		if res.Degraded {
			// This run still fails so that systemd keeps looking for the disk;
			// the queued start waits until this run has ended.
			if _, serr := (runner{}).Run(ctx, nil, "systemctl", "--no-block", "start", "rustfs.service"); serr != nil {
				fmt.Fprintln(stderr, "error: storage service could not be started")
			}
		}
		enc := json.NewEncoder(stdout)
		_ = enc.Encode(res)
		if err != nil {
			fmt.Fprintln(stderr, "error:", err)
			return 1
		}
		return 0
	}
	if len(args) == 2 && args[0] == "pool-ready" {
		missing, err := storageprov.CheckSlots(storageprov.HostSlots{}, args[1])
		if err != nil {
			fmt.Fprintln(stderr, "storage engine stays off:", err)
			return 1
		}
		if len(missing) != 0 {
			fmt.Fprintln(stderr, "storage engine starts without disks:", strings.Join(missing, ", "))
		}
		return 0
	}
	if len(args) >= 3 && args[0] == "rustfs-run" {
		return rustfsRun(args[1], args[2], args[3:], stderr)
	}
	if len(args) == 3 && args[0] == "rustfs-init" {
		created, err := storageprov.InitRustFS(args[1], args[2], time.Now())
		if err != nil {
			fmt.Fprintln(stderr, "error:", err)
			return 1
		}
		fmt.Fprintf(stdout, "{\"created\": %t}\n", created)
		return 0
	}
	if len(args) != 2 || (args[0] != "plan" && args[0] != "apply" && args[0] != "persist" && args[0] != "release" && args[0] != "rotate" && args[0] != "bundle" && args[0] != "bundle-verify" && args[0] != "bundle-extract") {
		fmt.Fprintln(stderr, "usage: urbackupos-storage {plan|apply|persist|release|rotate|bundle|bundle-verify|bundle-extract} request.json | rustfs-init DIR CA-OUT | rustfs-run DIR MOUNT-ROOT ARGS... | pool-open POOL-FILE KEY-DIR MOUNT-ROOT SLOT-LIST | pool-slots POOL-FILE SLOT-LIST | pool-ready MOUNT-ROOT")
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
	if args[0] == "rotate" {
		res, err := storageprov.Rotate(ctx, runner{}, req.Targets, req.KeyDir, req.MountRoot)
		if err != nil {
			fmt.Fprintln(stderr, "error:", err)
			return 1
		}
		result = map[string]any{"rotated": res, "bundle_required": true}
	} else if args[0] == "bundle" {
		m, err := storageprov.CreateBundle(ctx, runner{}, req.Targets, req.KeyDir, req.Recipient, req.Out)
		if err != nil {
			fmt.Fprintln(stderr, "error:", err)
			return 1
		}
		result = m
	} else if args[0] == "bundle-verify" || args[0] == "bundle-extract" {
		identity, err := secrets.ReadIdentity(req.IdentityFile)
		if err != nil {
			fmt.Fprintln(stderr, "error: identity file rejected")
			return 1
		}
		var m storageprov.BundleManifest
		if args[0] == "bundle-verify" {
			m, _, err = storageprov.OpenBundle(req.Bundle, identity)
		} else {
			m, err = storageprov.ExtractBundle(req.Bundle, identity, req.Dest)
		}
		if err != nil {
			fmt.Fprintln(stderr, "error:", err)
			return 1
		}
		result = m
	} else if args[0] == "release" {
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

// rustfsEngine is the only program rustfs-run starts (from the image payload).
const rustfsEngine = "/usr/libexec/urbackupos/rustfs"

// rustfsRun replaces itself with the engine and hands it the maintenance
// identity in its environment. It refuses to start without valid credentials,
// so RustFS never falls back to its built-in defaults, and unless every slot
// is a mounted disk or a protected placeholder, so it never writes to the
// system disk.
func rustfsRun(dir, mountRoot string, engineArgs []string, stderr io.Writer) int {
	env, err := rustfsEnv(dir, os.Environ())
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	if _, err := storageprov.CheckSlots(storageprov.HostSlots{}, mountRoot); err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	err = execEngine(rustfsEngine, append([]string{"rustfs"}, engineArgs...), env)
	fmt.Fprintln(stderr, "error: cannot start the engine:", err)
	return 1
}

func rustfsEnv(dir string, base []string) ([]string, error) {
	access, secret, err := storageprov.RustFSCredentials(dir)
	if err != nil {
		return nil, err
	}
	env := make([]string, 0, len(base)+2)
	for _, kv := range base {
		if strings.HasPrefix(kv, "RUSTFS_ACCESS_KEY=") || strings.HasPrefix(kv, "RUSTFS_SECRET_KEY=") {
			continue
		}
		env = append(env, kv)
	}
	return append(env, "RUSTFS_ACCESS_KEY="+access, "RUSTFS_SECRET_KEY="+secret), nil
}
