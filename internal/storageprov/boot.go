package storageprov

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	bootBegin = "# BEGIN urbackupos-pool (managed, do not edit)"
	bootEnd   = "# END urbackupos-pool"
)

// BootConfig names the files that make the provisioned slots return after a
// reboot. Paths are parameters only so tests can use temporary files.
type BootConfig struct {
	Crypttab  string
	Fstab     string
	MountRoot string
	KeyDir    string
	// PoolFile, when set, replaces crypttab/fstab: the slots are written to
	// this file on the services partition (see poolfile.go) and Crypttab and
	// Fstab are not touched.
	PoolFile string
	// Shape is recorded in the pool file; crypttab and fstab have no place for
	// it and hold only the standard pool.
	Shape Shape
}

// PersistBoot writes one crypttab and one fstab line per slot inside a
// managed block, replacing only that block. Each target must currently be a
// whole disk with a LUKS2 container, an open mapper ubos-<slot> and a mount at
// MountRoot/<slot>; anything else refuses the whole operation before any file
// is touched. Entries use nofail so a missing disk cannot block the boot;
// the storage service must require all mounts before it starts.
func PersistBoot(ctx context.Context, r Runner, targets []Target, c BootConfig) error {
	paths := []string{c.Crypttab, c.Fstab, c.MountRoot, c.KeyDir}
	if c.PoolFile != "" {
		paths = []string{c.PoolFile, c.MountRoot, c.KeyDir}
	}
	for _, p := range paths {
		if !filepath.IsAbs(p) || filepath.Clean(p) != p {
			return errors.New("boot paths must be clean absolute paths")
		}
	}
	shape := c.Shape.orStandard()
	if c.PoolFile == "" && !shape.standard() {
		return errNeedsPoolFile
	}
	devices, err := Observe(ctx, r)
	if err != nil {
		return err
	}
	var crypt, fstab []string
	var pool []PoolSlot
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
		mount := filepath.Join(c.MountRoot, t.Slot)
		mapper := "ubos-" + t.Slot
		if disk == nil || disk.Type != "disk" || disk.FSType != "crypto_LUKS" || !uuidName.MatchString(disk.UUID) || len(disk.Children) != 1 {
			return fmt.Errorf("slot %s is not an open LUKS disk", t.Slot)
		}
		m := disk.Children[0]
		if m.Type != "crypt" || m.Name != mapper || m.FSType != "xfs" || len(m.Mounts) != 1 || m.Mounts[0] != mount {
			return fmt.Errorf("slot %s is not mounted as expected", t.Slot)
		}
		pool = append(pool, PoolSlot{Slot: t.Slot, Serial: t.Serial, LUKSUUID: disk.UUID})
		crypt = append(crypt, fmt.Sprintf("%s UUID=%s %s luks,nofail,x-systemd.device-timeout=30s", mapper, disk.UUID, filepath.Join(c.KeyDir, mapper+".key")))
		// The mapper device appears only after unlocking. All slots unlock in
		// parallel at boot (Argon2): in the lab 8 slots on 2 vCPUs took up to
		// 44 s, so 30 s dropped mounts and kept rustfs.service from starting.
		// nofail keeps boot independent of the pool; only rustfs.service waits.
		fstab = append(fstab, fmt.Sprintf("/dev/mapper/%s %s xfs defaults,nofail,x-systemd.device-timeout=5min 0 0", mapper, mount))
	}
	if c.PoolFile != "" {
		return writePool(c.PoolFile, Pool{Shape: shape, Slots: pool})
	}
	if err := replaceBlock(c.Crypttab, crypt); err != nil {
		return err
	}
	if err := replaceBlock(c.Fstab, fstab); err != nil {
		return err
	}
	// Regenerate the cryptsetup and mount units from the new files.
	if _, err := r.Run(ctx, nil, "systemctl", "daemon-reload"); err != nil {
		return errors.New("boot files written but systemctl daemon-reload failed")
	}
	return nil
}

// replaceBlock rewrites path atomically with lines inside the managed block,
// keeping all other content byte for byte.
func replaceBlock(path string, lines []string) error {
	old, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return errors.New("boot file is not readable")
	}
	text := string(old)
	if a := strings.Index(text, bootBegin); a >= 0 {
		b := strings.Index(text[a:], bootEnd)
		if b < 0 {
			return errors.New("boot file has an unterminated managed block")
		}
		end := a + b + len(bootEnd)
		text = text[:a] + text[min(end+1, len(text)):]
	}
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	text += bootBegin + "\n" + strings.Join(lines, "\n") + "\n" + bootEnd + "\n"
	mode := os.FileMode(0o644)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".ubos-boot-")
	if err != nil {
		return errors.New("boot file directory is not writable")
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.WriteString(text); err != nil || tmp.Chmod(mode) != nil || tmp.Sync() != nil || tmp.Close() != nil {
		return errors.New("boot file could not be written")
	}
	return os.Rename(tmp.Name(), path)
}
