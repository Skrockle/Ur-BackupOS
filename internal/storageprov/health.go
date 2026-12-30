package storageprov

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
)

// PoolState says what the disks in use mean for the data. Failures count per
// group, so the group with the smallest reserve decides. It describes the disks only: whether the
// engine runs and whether a returned disk has been rebuilt is not part of it.
type PoolState string

const (
	// PoolUnknown: the state could not be determined. Never treat it as fine.
	PoolUnknown PoolState = "unknown"
	// PoolComplete: all disks are mounted.
	PoolComplete PoolState = "complete"
	// PoolReduced: disks are missing, and in every group one more may fail.
	PoolReduced PoolState = "reduced"
	// PoolNoReserve: a group has just enough disks; one more failure there
	// stops the storage.
	PoolNoReserve PoolState = "no-reserve"
	// PoolStopped: a group has too few disks; the storage cannot start or
	// write.
	PoolStopped PoolState = "stopped"
)

// MissingSlot is a slot without a mounted disk.
type MissingSlot struct {
	Slot string `json:"slot"`
	// Serial is the recorded serial of the disk, empty when not known.
	Serial string `json:"serial,omitempty"`
	// Attached: the disk is there but not open and mounted at its place.
	Attached bool `json:"attached"`
}

// PoolHealth is the observed state. Missing is filled only when State is
// known; Mounted is then the number of disks in use.
type PoolHealth struct {
	State   PoolState     `json:"state"`
	Mounted int           `json:"mounted"`
	Missing []MissingSlot `json:"missing,omitempty"`
	// Members are the disks in use, in the order of their slots.
	Members []Member `json:"members,omitempty"`
	// Layout is the shape the state was derived from.
	Layout Layout `json:"layout"`
	// Spares says per group how many more disks may fail before the storage
	// stops; negative means too few already.
	Spares []int `json:"spares,omitempty"`
}

// CheckPoolHealth derives the state from one device observation and the
// recorded pool. Without recorded slots the standard pool is assumed and only
// the slot names are known; a system on which no slot is mounted at all is unknown instead of stopped,
// because it may not have a pool. Anything contradictory is unknown.
func CheckPoolHealth(devices []Device, pool Pool, mountRoot string) PoolHealth {
	unknown := PoolHealth{State: PoolUnknown}
	slots, layout := pool.Slots, StandardLayout()
	recorded := map[string]PoolSlot{}
	if len(slots) != 0 {
		if pool.check() != nil {
			return unknown
		}
		layout = pool.Layout
		for _, s := range slots {
			recorded[s.Slot] = s
		}
	}
	// PoolMembers refuses an open slot that is not mounted at its place. Here
	// that slot is simply not in use, so the disks are looked at one by one.
	mounted, attached := map[string]Member{}, map[string]bool{}
	for _, d := range devices {
		if d.Type != "disk" || d.FSType != "crypto_LUKS" {
			continue
		}
		for _, s := range slots {
			if d.UUID == s.LUKSUUID {
				if attached[s.Slot] {
					return unknown // two disks claim the same volume
				}
				attached[s.Slot] = true
			}
		}
		members, err := PoolMembers([]Device{d}, mountRoot)
		if err != nil || len(members) == 0 {
			continue
		}
		m := members[0]
		if mounted[m.Slot].Slot != "" || len(slots) != 0 && recorded[m.Slot].LUKSUUID != m.UUID {
			return unknown
		}
		mounted[m.Slot] = m
	}
	if len(slots) == 0 && len(mounted) == 0 {
		return unknown
	}
	h := PoolHealth{Layout: layout}
	for _, slot := range layout.SlotNames() {
		if m, ok := mounted[slot]; ok {
			h.Mounted++
			h.Members = append(h.Members, m)
			continue
		}
		h.Missing = append(h.Missing, MissingSlot{Slot: slot, Serial: recorded[slot].Serial, Attached: attached[slot]})
	}
	if h.Mounted != len(mounted) {
		return unknown // a slot outside the layout
	}
	h.Spares = layout.spares(func(slot string) bool { return mounted[slot].Slot != "" })
	switch spare := slices.Min(h.Spares); {
	case spare < 0:
		h.State = PoolStopped
	case len(h.Missing) == 0:
		h.State = PoolComplete
	case spare == 0:
		h.State = PoolNoReserve
	default:
		h.State = PoolReduced
	}
	return h
}

// ObservePoolHealth reads the disks and the public slot list and returns the
// state. It needs no privileges and changes nothing. A slot list that does not
// exist only costs the serials; one that cannot be trusted makes the state
// unknown.
func ObservePoolHealth(ctx context.Context, r Runner, slotList, mountRoot string) PoolHealth {
	pool, err := readSlotList(slotList)
	if err != nil {
		return PoolHealth{State: PoolUnknown}
	}
	devices, err := Observe(ctx, r)
	if err != nil {
		return PoolHealth{State: PoolUnknown}
	}
	return CheckPoolHealth(devices, pool, mountRoot)
}

const (
	slotListFormat  = "urbackupos-pool-slots-v1"
	slotListFormat2 = "urbackupos-pool-slots-v2"
)

// WriteSlotList publishes the slots of a standard pool, see WritePoolList.
func WriteSlotList(path string, slots []PoolSlot) error {
	return WritePoolList(path, Pool{Shape: Shape{Layout: StandardLayout()}, Slots: slots})
}

// WritePoolList publishes the recorded pool for unprivileged readers. The pool
// file itself stays private to root; the list holds the layout, slot names,
// serials and volume UUIDs, no keys and no key paths.
func WritePoolList(path string, pool Pool) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return errors.New("slot list path must be clean and absolute")
	}
	list, err := encodePool(pool, slotListFormat, slotListFormat2)
	if err != nil {
		return err
	}
	data, err := json.Marshal(list)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".ubos-slots-")
	if err != nil {
		return errors.New("slot list directory is not writable")
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(append(data, '\n')); err != nil || tmp.Chmod(0o644) != nil || tmp.Close() != nil {
		return errors.New("slot list could not be written")
	}
	if os.Rename(tmp.Name(), path) != nil {
		return errors.New("slot list could not be replaced")
	}
	return nil
}

// PublishSlots writes the public slot list from the private pool file. If that
// fails no list remains: an outdated one would name the wrong disks.
func PublishSlots(poolFile, slotList string) error {
	pool, err := ReadPool(poolFile)
	if err == nil {
		err = WritePoolList(slotList, pool)
	}
	if err != nil {
		_ = os.Remove(slotList)
	}
	return err
}

// PublishedShape is the shape of the pool as the public slot list names it.
// Without a list it is the standard pool.
func PublishedShape(slotList string) (Shape, error) {
	pool, err := readSlotList(slotList)
	return pool.Shape.orStandard(), err
}

func readSlotList(path string) (Pool, error) {
	info, err := os.Lstat(path)
	if path == "" || errors.Is(err, os.ErrNotExist) {
		return Pool{}, nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o022 != 0 {
		return Pool{}, errors.New("slot list cannot be trusted")
	}
	f, err := os.Open(path)
	if err != nil {
		return Pool{}, errors.New("slot list unreadable")
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxPoolFile))
	if err != nil {
		return Pool{}, errors.New("slot list unreadable")
	}
	pool, err := decodePool(data, slotListFormat, slotListFormat2)
	if err != nil {
		return Pool{}, errors.New("slot list is malformed")
	}
	return pool, nil
}
