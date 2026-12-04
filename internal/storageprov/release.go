package storageprov

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

// Release unmounts and closes the named slots so that a failed or replaced
// disk can be provisioned again. It never writes to a disk. Every target must
// currently be an open LUKS disk whose mapper ubos-<slot> is mounted exactly
// at mountRoot/<slot>; anything else refuses the whole operation before any
// command runs. The caller must have stopped the storage service first: a
// busy mount makes umount fail and Release stops without closing anything.
func Release(ctx context.Context, r Runner, targets []Target, mountRoot string) error {
	if !filepath.IsAbs(mountRoot) || filepath.Clean(mountRoot) != mountRoot {
		return errors.New("mount root must be a clean absolute path")
	}
	devices, err := Observe(ctx, r)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	orphans := map[string]bool{}
	for _, t := range targets {
		if !slotName.MatchString(t.Slot) || !serialName.MatchString(t.Serial) || seen[t.Slot] {
			return errors.New("slot or serial is invalid or duplicated")
		}
		seen[t.Slot] = true
		mapper := "ubos-" + t.Slot
		node, parent := findMapper(devices, mapper)
		if node == nil || node.Type != "crypt" || len(node.Mounts) != 1 || node.Mounts[0] != filepath.Join(mountRoot, t.Slot) {
			return fmt.Errorf("slot %s is not mounted as expected", t.Slot)
		}
		var disk *Device
		for i := range devices {
			if devices[i].Serial == t.Serial {
				if disk != nil {
					return fmt.Errorf("serial %s does not identify exactly one disk", t.Serial)
				}
				disk = &devices[i]
			}
		}
		switch {
		case parent != "" && parent == t.Serial:
			// healthy: the mapper sits on the named disk
		case parent == "" && (disk == nil || (disk.Type == "disk" && disk.FSType == "crypto_LUKS" && len(disk.Children) == 0)):
			// failed: the mapper lost its disk (or the disk vanished) but still
			// holds the slot's mount; the named disk shows no other use
			orphans[t.Slot] = true
		default:
			return fmt.Errorf("slot %s is not an open LUKS disk", t.Slot)
		}
	}
	for _, t := range targets {
		mapper := "ubos-" + t.Slot
		mountPoint := filepath.Join(mountRoot, t.Slot)
		if _, err := r.Run(ctx, nil, "umount", mountPoint); err != nil {
			// Only a mapper that lost its disk may be detached lazily; a
			// healthy busy mount means the service is still running.
			if !orphans[t.Slot] {
				return fmt.Errorf("slot %s: umount failed (is the storage service stopped?)", t.Slot)
			}
			if _, err := r.Run(ctx, nil, "umount", "-l", mountPoint); err != nil {
				return fmt.Errorf("slot %s: lazy umount of the failed slot failed", t.Slot)
			}
		}
		// The boot unit closes the mapper it opened; ignore its absence.
		_, _ = r.Run(ctx, nil, "systemctl", "stop", cryptsetupUnit(mapper))
		current, err := Observe(ctx, r)
		if err != nil {
			return err
		}
		if node, _ := findMapper(current, mapper); node != nil {
			if _, err := r.Run(ctx, nil, "cryptsetup", "close", mapper); err != nil {
				return fmt.Errorf("slot %s: cryptsetup close failed", t.Slot)
			}
		}
	}
	return nil
}

// findMapper locates a device-mapper node by name anywhere in the tree and
// returns the serial of its parent disk ("" for a top-level node).
func findMapper(devices []Device, name string) (*Device, string) {
	var walk func(list []Device, parent string) (*Device, string)
	walk = func(list []Device, parent string) (*Device, string) {
		for i := range list {
			if list[i].Name == name {
				return &list[i], parent
			}
			if n, p := walk(list[i].Children, list[i].Serial); n != nil {
				return n, p
			}
		}
		return nil, ""
	}
	return walk(devices, "")
}

// cryptsetupUnit returns the systemd unit name for a mapper as
// systemd-escape would: every "-" in the instance becomes "\x2d".
func cryptsetupUnit(mapper string) string {
	return "systemd-cryptsetup@" + strings.ReplaceAll(mapper, "-", `\x2d`) + ".service"
}
