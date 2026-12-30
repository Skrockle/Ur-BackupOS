package storageprov

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"ur-backupos/internal/strictjson"
)

// Pool file (docs/architecture/2026-12-20-pool-file-ab.md). On the appliance
// the slot definitions live on the services partition instead of in
// /etc/crypttab and /etc/fstab of the running system slot: an A/B update
// installs a fresh system slot, and the pool must come back without copying
// files between slots. urbackupos-pool-open.service opens the slots from it
// after /srv/ubos is mounted, one after the other.

const (
	poolFileFormat  = "urbackupos-pool-v1"
	poolFileFormat2 = "urbackupos-pool-v2"
)

// PoolSlot is one data slot: the disk is identified by its LUKS UUID, the
// serial is recorded for display and diagnosis only.
type PoolSlot struct {
	Slot     string `json:"slot"`
	Serial   string `json:"serial"`
	LUKSUUID string `json:"luks_uuid"`
}

// Shape is how the disks of a pool are used: the groups of the engine and the
// serials of the reserve disks. A reserve disk is only recorded; it has no
// slot, is never written to and never takes over by itself.
type Shape struct {
	Layout  Layout   `json:"layout"`
	Reserve []string `json:"reserve,omitempty"`
}

// standard is the shape of every pool from before layouts were recorded.
func (s Shape) standard() bool { return s.Layout == StandardLayout() && len(s.Reserve) == 0 }

func (s Shape) orStandard() Shape {
	if s.Layout == (Layout{}) {
		s.Layout = StandardLayout()
	}
	return s
}

func (s Shape) check() error {
	if err := s.Layout.Check(); err != nil {
		return err
	}
	if s.Layout.Disks()+len(s.Reserve) > MaxPoolDisks {
		return errors.New("too many disks")
	}
	seen := map[string]bool{}
	for _, serial := range s.Reserve {
		if !serialName.MatchString(serial) || seen[serial] {
			return errors.New("reserve disk is invalid or duplicated")
		}
		seen[serial] = true
	}
	return nil
}

var errNeedsPoolFile = errors.New("only the standard pool of eight disks works without a pool file")

// Pool is a recorded pool. Slots are s0 to the last one of the layout.
type Pool struct {
	Shape
	Slots []PoolSlot
}

// check refuses a pool whose slots contradict its layout.
func (p Pool) check() error {
	if err := p.Shape.check(); err != nil {
		return err
	}
	if len(p.Slots) != p.Layout.Disks() {
		return fmt.Errorf("pool has %d slots, its layout needs %d", len(p.Slots), p.Layout.Disks())
	}
	names := p.Layout.SlotNames()
	uuids := map[string]bool{}
	for i, s := range p.Slots {
		if s.Slot != names[i] || !serialName.MatchString(s.Serial) || !uuidName.MatchString(s.LUKSUUID) || uuids[s.LUKSUUID] {
			return errors.New("pool has an invalid or duplicated slot")
		}
		if slices.Contains(p.Reserve, s.Serial) {
			return errors.New("a reserve disk is also a slot")
		}
		uuids[s.LUKSUUID] = true
	}
	return nil
}

// poolFile is the stored form. The standard pool keeps the first format byte
// for byte, so an earlier program version still opens it after a rollback. Any
// other shape uses the second format, which an earlier version refuses.
type poolFile struct {
	Format  string     `json:"format"`
	Layout  *Layout    `json:"layout,omitempty"`
	Reserve []string   `json:"reserve,omitempty"`
	Slots   []PoolSlot `json:"slots"`
}

// maxPoolFile leaves room for MaxPoolDisks slots with the longest serials.
const maxPoolFile = 512 << 10

func encodePool(p Pool, v1, v2 string) (poolFile, error) {
	p.Slots = slices.Clone(p.Slots)
	slices.SortFunc(p.Slots, func(a, b PoolSlot) int { return compareSlots(a.Slot, b.Slot) })
	if err := p.check(); err != nil {
		return poolFile{}, err
	}
	if p.standard() {
		return poolFile{Format: v1, Slots: p.Slots}, nil
	}
	return poolFile{Format: v2, Layout: &p.Layout, Reserve: p.Reserve, Slots: p.Slots}, nil
}

func decodePool(data []byte, v1, v2 string) (Pool, error) {
	var f poolFile
	if err := strictjson.Decode(data, &f); err != nil {
		return Pool{}, errors.New("not valid JSON of the expected form")
	}
	p := Pool{Shape: Shape{Layout: StandardLayout()}, Slots: f.Slots}
	switch {
	case f.Format == v1 && f.Layout == nil && f.Reserve == nil:
	case f.Format == v2 && f.Layout != nil:
		p.Layout, p.Reserve = *f.Layout, f.Reserve
	default:
		return Pool{}, errors.New("format and layout do not match")
	}
	slices.SortFunc(p.Slots, func(a, b PoolSlot) int { return compareSlots(a.Slot, b.Slot) })
	return p, p.check()
}

// writePool replaces the pool file atomically (0600, root on the appliance).
// The slots were verified against the live block tree by the caller.
func writePool(path string, pool Pool) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return errors.New("pool file path must be clean and absolute")
	}
	f, err := encodePool(pool, poolFileFormat, poolFileFormat2)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(f, "", "  ")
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

// compareSlots orders s2 before s10.
func compareSlots(a, b string) int {
	return cmp.Or(cmp.Compare(len(a), len(b)), strings.Compare(a, b))
}

// ReadPool reads and strictly checks a pool file. An unknown or contradictory
// layout is an error, and nothing of the pool is opened or started then.
func ReadPool(path string) (Pool, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return Pool{}, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 || info.Size() > maxPoolFile {
		return Pool{}, errors.New("pool file must be a private regular file")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Pool{}, errors.New("pool file unreadable")
	}
	p, err := decodePool(data, poolFileFormat, poolFileFormat2)
	if err != nil {
		return Pool{}, fmt.Errorf("pool file is malformed: %w", err)
	}
	return p, nil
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
	pool, err := ReadPool(file)
	if err != nil {
		return OpenPoolResult{Failed: map[string]string{}}, err
	}
	return openSlots(ctx, r, pool.Slots, keyDir, mountRoot)
}

func openSlots(ctx context.Context, r Runner, slots []PoolSlot, keyDir, mountRoot string) (OpenPoolResult, error) {
	res := OpenPoolResult{Failed: map[string]string{}}
	for _, p := range []string{keyDir, mountRoot} {
		if !filepath.IsAbs(p) || filepath.Clean(p) != p {
			return res, errors.New("paths must be clean and absolute")
		}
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
		slices.SortFunc(names, compareSlots)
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
