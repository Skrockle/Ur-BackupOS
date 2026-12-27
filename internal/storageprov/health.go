package storageprov

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"

	"ur-backupos/internal/strictjson"
)

// PoolState says how many disks of the eight-disk pool are in use and what
// that means for the data (EC:2). It describes the disks only: whether the
// engine runs and whether a returned disk has been rebuilt is not part of it.
type PoolState string

const (
	// PoolUnknown: the state could not be determined. Never treat it as fine.
	PoolUnknown PoolState = "unknown"
	// PoolComplete: all eight disks are mounted.
	PoolComplete PoolState = "complete"
	// PoolReduced: seven disks; one more may fail.
	PoolReduced PoolState = "reduced"
	// PoolNoReserve: six disks; new data has no reserve and any further
	// failure stops the storage.
	PoolNoReserve PoolState = "no-reserve"
	// PoolStopped: fewer than six disks; the storage cannot work.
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
}

// CheckPoolHealth derives the state from one device observation. slots are the
// recorded slots of the pool; without them only the slot names are known, and
// a system on which no slot is mounted at all is unknown instead of stopped,
// because it may not have a pool. Anything contradictory is unknown.
func CheckPoolHealth(devices []Device, slots []PoolSlot, mountRoot string) PoolHealth {
	unknown := PoolHealth{State: PoolUnknown}
	recorded := map[string]PoolSlot{}
	for _, s := range slots {
		recorded[s.Slot] = s
	}
	if len(slots) != 0 && (len(slots) != PoolSlots || len(recorded) != PoolSlots) {
		return unknown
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
	h := PoolHealth{}
	for i := 0; i < PoolSlots; i++ {
		slot := fmt.Sprintf("s%d", i)
		if len(slots) != 0 && recorded[slot].Slot == "" {
			return unknown
		}
		if m, ok := mounted[slot]; ok {
			h.Mounted++
			h.Members = append(h.Members, m)
			continue
		}
		h.Missing = append(h.Missing, MissingSlot{Slot: slot, Serial: recorded[slot].Serial, Attached: attached[slot]})
	}
	if h.Mounted != len(mounted) {
		return unknown // a slot outside s0 to s7
	}
	switch {
	case h.Mounted == PoolSlots:
		h.State = PoolComplete
	case h.Mounted == PoolSlots-1:
		h.State = PoolReduced
	case h.Mounted == PoolSlots-2:
		h.State = PoolNoReserve
	default:
		h.State = PoolStopped
	}
	return h
}

// ObservePoolHealth reads the disks and the public slot list and returns the
// state. It needs no privileges and changes nothing. A slot list that does not
// exist only costs the serials; one that cannot be trusted makes the state
// unknown.
func ObservePoolHealth(ctx context.Context, r Runner, slotList, mountRoot string) PoolHealth {
	slots, err := readSlotList(slotList)
	if err != nil {
		return PoolHealth{State: PoolUnknown}
	}
	devices, err := Observe(ctx, r)
	if err != nil {
		return PoolHealth{State: PoolUnknown}
	}
	return CheckPoolHealth(devices, slots, mountRoot)
}

const slotListFormat = "urbackupos-pool-slots-v1"

// WriteSlotList publishes the recorded slots for unprivileged readers. The
// pool file itself stays private to root; the list holds slot names, serials
// and volume UUIDs, no keys and no key paths.
func WriteSlotList(path string, slots []PoolSlot) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return errors.New("slot list path must be clean and absolute")
	}
	sorted := slices.Clone(slots)
	slices.SortFunc(sorted, func(a, b PoolSlot) int {
		if slotLess(a.Slot, b.Slot) {
			return -1
		}
		return 1
	})
	data, err := json.Marshal(poolFile{Format: slotListFormat, Slots: sorted})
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
	slots, err := ReadPoolFile(poolFile)
	if err == nil {
		err = WriteSlotList(slotList, slots)
	}
	if err != nil {
		_ = os.Remove(slotList)
	}
	return err
}

func readSlotList(path string) ([]PoolSlot, error) {
	info, err := os.Lstat(path)
	if path == "" || errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o022 != 0 {
		return nil, errors.New("slot list cannot be trusted")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, errors.New("slot list unreadable")
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 16<<10))
	if err != nil {
		return nil, errors.New("slot list unreadable")
	}
	var list poolFile
	if strictjson.Decode(data, &list) != nil || list.Format != slotListFormat || len(list.Slots) == 0 {
		return nil, errors.New("slot list is malformed")
	}
	for _, s := range list.Slots {
		if !slotName.MatchString(s.Slot) || !serialName.MatchString(s.Serial) || !uuidName.MatchString(s.LUKSUUID) {
			return nil, errors.New("slot list has an invalid slot")
		}
	}
	return list.Slots, nil
}
