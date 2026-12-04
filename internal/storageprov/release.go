package storageprov

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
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
	for _, t := range targets {
		if !slotName.MatchString(t.Slot) || !serialName.MatchString(t.Serial) || seen[t.Slot] {
			return errors.New("slot or serial is invalid or duplicated")
		}
		seen[t.Slot] = true
		var disk *Device
		for i := range devices {
			if devices[i].Serial == t.Serial {
				if disk != nil {
					return fmt.Errorf("serial %s does not identify exactly one disk", t.Serial)
				}
				disk = &devices[i]
			}
		}
		if disk == nil || disk.Type != "disk" || disk.FSType != "crypto_LUKS" || len(disk.Children) != 1 {
			return fmt.Errorf("slot %s is not an open LUKS disk", t.Slot)
		}
		m := disk.Children[0]
		if m.Type != "crypt" || m.Name != "ubos-"+t.Slot || len(m.Mounts) != 1 || m.Mounts[0] != filepath.Join(mountRoot, t.Slot) {
			return fmt.Errorf("slot %s is not mounted as expected", t.Slot)
		}
	}
	for _, t := range targets {
		mapper := "ubos-" + t.Slot
		if _, err := r.Run(ctx, nil, "umount", filepath.Join(mountRoot, t.Slot)); err != nil {
			return fmt.Errorf("slot %s: umount failed (is the storage service stopped?)", t.Slot)
		}
		// The boot unit closes the mapper it opened; ignore its absence.
		_, _ = r.Run(ctx, nil, "systemctl", "stop", "systemd-cryptsetup@"+mapper+".service")
		current, err := Observe(ctx, r)
		if err != nil {
			return err
		}
		if stillOpen(current, t.Serial) {
			if _, err := r.Run(ctx, nil, "cryptsetup", "close", mapper); err != nil {
				return fmt.Errorf("slot %s: cryptsetup close failed", t.Slot)
			}
		}
	}
	return nil
}

func stillOpen(devices []Device, serial string) bool {
	for _, d := range devices {
		if d.Serial == serial {
			return len(d.Children) > 0
		}
	}
	return false
}
