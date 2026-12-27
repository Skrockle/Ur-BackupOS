package storageprov

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"ur-backupos/internal/strictjson"
)

// Pool file (docs/architecture/2026-12-20-pool-file-ab.md). On the appliance
// the slot definitions live on the services partition instead of in
// /etc/crypttab and /etc/fstab of the running system slot: an A/B update
// installs a fresh system slot, and the pool must come back without copying
// files between slots. urbackupos-pool-open.service opens the slots from it
// after /srv/ubos is mounted, one after the other.

const poolFileFormat = "urbackupos-pool-v1"

// PoolSlot is one data slot: the disk is identified by its LUKS UUID, the
// serial is recorded for display and diagnosis only.
type PoolSlot struct {
	Slot     string `json:"slot"`
	Serial   string `json:"serial"`
	LUKSUUID string `json:"luks_uuid"`
}

type poolFile struct {
	Format string     `json:"format"`
	Slots  []PoolSlot `json:"slots"`
}

// writePoolFile replaces the pool file atomically (0600, root on the
// appliance). The slots were verified against the live block tree by the caller.
func writePoolFile(path string, slots []PoolSlot) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return errors.New("pool file path must be clean and absolute")
	}
	sorted := append([]PoolSlot(nil), slots...)
	sort.Slice(sorted, func(i, j int) bool { return slotLess(sorted[i].Slot, sorted[j].Slot) })
	data, err := json.MarshalIndent(poolFile{Format: poolFileFormat, Slots: sorted}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return errors.New("pool file directory cannot be created")
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".ubos-pool-")
	if err != nil {
		return errors.New("pool file directory is not writable")
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(append(data, '\n')); err != nil || tmp.Chmod(0o600) != nil || tmp.Sync() != nil || tmp.Close() != nil {
		return errors.New("pool file could not be written")
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return errors.New("pool file could not be replaced")
	}
	return syncDir(filepath.Dir(path))
}

func slotLess(a, b string) bool {
	if len(a) != len(b) {
		return len(a) < len(b)
	}
	return a < b
}

// ReadPoolFile reads and strictly checks a pool file.
func ReadPoolFile(path string) ([]PoolSlot, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 || info.Size() > 16<<10 {
		return nil, errors.New("pool file must be a private regular file")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, errors.New("pool file unreadable")
	}
	var f poolFile
	if err := strictjson.Decode(data, &f); err != nil || f.Format != poolFileFormat || len(f.Slots) == 0 || len(f.Slots) > 64 {
		return nil, errors.New("pool file is malformed")
	}
	slots, uuids := map[string]bool{}, map[string]bool{}
	for _, s := range f.Slots {
		if !slotName.MatchString(s.Slot) || !serialName.MatchString(s.Serial) || !uuidName.MatchString(s.LUKSUUID) || slots[s.Slot] || uuids[s.LUKSUUID] {
			return nil, errors.New("pool file has an invalid or duplicated slot")
		}
		slots[s.Slot], uuids[s.LUKSUUID] = true, true
	}
	return f.Slots, nil
}

// OpenPoolResult reports per slot what OpenPool did.
type OpenPoolResult struct {
	Opened  []string          `json:"opened"`
	Present []string          `json:"already_open"`
	Failed  map[string]string `json:"failed,omitempty"`
	// Missing are the failed slots whose disk is not there at all.
	Missing []string `json:"missing,omitempty"`
	// Degraded: the missing slots are protected and the engine may start.
	Degraded bool `json:"degraded,omitempty"`
}

// OpenPool opens and mounts every slot of the pool file, one at a time (each
// unlock costs Argon2 memory and CPU). A slot that is already open and mounted
// at its place is left alone; a slot open elsewhere, a missing disk or a
// failing step is reported and the other slots still open. It never formats,
// closes or unmounts anything. The error is non-nil when any slot failed.
func OpenPool(ctx context.Context, r Runner, file, keyDir, mountRoot string) (OpenPoolResult, error) {
	res := OpenPoolResult{Failed: map[string]string{}}
	for _, p := range []string{keyDir, mountRoot} {
		if !filepath.IsAbs(p) || filepath.Clean(p) != p {
			return res, errors.New("paths must be clean and absolute")
		}
	}
	slots, err := ReadPoolFile(file)
	if err != nil {
		return res, err
	}
	devices, err := Observe(ctx, r)
	if err != nil {
		return res, err
	}
	for _, s := range slots {
		mapper := "ubos-" + s.Slot
		mount := filepath.Join(mountRoot, s.Slot)
		var disk *Device
		count := 0
		for i := range devices {
			if devices[i].FSType == "crypto_LUKS" && devices[i].UUID == s.LUKSUUID {
				disk = &devices[i]
				count++
			}
		}
		if count != 1 || disk.Type != "disk" || len(disk.Children) > 1 {
			res.Failed[s.Slot] = "disk not found exactly once"
			if count == 0 {
				res.Missing = append(res.Missing, s.Slot)
			}
			continue
		}
		if len(disk.Children) == 1 {
			m := disk.Children[0]
			switch {
			case m.Type != "crypt" || m.Name != mapper:
				res.Failed[s.Slot] = "disk is open under another name"
			case len(m.Mounts) == 1 && m.Mounts[0] == mount:
				res.Present = append(res.Present, s.Slot)
			case len(m.Mounts) == 0 || (len(m.Mounts) == 1 && m.Mounts[0] == ""):
				if err := mountSlot(ctx, r, mapper, mount); err != nil {
					res.Failed[s.Slot] = err.Error()
				} else {
					res.Opened = append(res.Opened, s.Slot)
				}
			default:
				res.Failed[s.Slot] = "slot is mounted elsewhere"
			}
			continue
		}
		if strings.ContainsAny(disk.Name, "/ ") || disk.Name == "" {
			res.Failed[s.Slot] = "disk name invalid"
			continue
		}
		keyPath := filepath.Join(keyDir, mapper+".key")
		if info, err := os.Lstat(keyPath); err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 {
			res.Failed[s.Slot] = "key file missing or not private"
			continue
		}
		if _, err := r.Run(ctx, nil, "cryptsetup", "open", "--type", "luks2", "--key-file", keyPath, "/dev/"+disk.Name, mapper); err != nil {
			res.Failed[s.Slot] = "cryptsetup open failed"
			continue
		}
		if err := mountSlot(ctx, r, mapper, mount); err != nil {
			res.Failed[s.Slot] = err.Error()
			continue
		}
		res.Opened = append(res.Opened, s.Slot)
	}
	if len(res.Failed) != 0 {
		names := make([]string, 0, len(res.Failed))
		for slot := range res.Failed {
			names = append(names, slot)
		}
		sort.Slice(names, func(i, j int) bool { return slotLess(names[i], names[j]) })
		return res, fmt.Errorf("slots not opened: %s", strings.Join(names, ", "))
	}
	return res, nil
}

func mountSlot(ctx context.Context, r Runner, mapper, mount string) error {
	if _, err := r.Run(ctx, nil, "mkdir", "-p", mount); err != nil {
		return errors.New("mkdir failed")
	}
	if _, err := r.Run(ctx, nil, "mount", "/dev/mapper/"+mapper, mount); err != nil {
		return errors.New("mount failed")
	}
	return nil
}
