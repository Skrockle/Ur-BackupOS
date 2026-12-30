package storageprov

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ur-backupos/internal/testsupport"
)

const healthRoot = "/mnt/ubos-pool"

func healthPool() ([]Device, []PoolSlot) {
	var devices []Device
	var slots []PoolSlot
	for i := 0; i < PoolSlots; i++ {
		slot, serial := fmt.Sprintf("s%d", i), fmt.Sprintf("SERIAL-%d", i)
		uuid := fmt.Sprintf("00000000-0000-4000-8000-00000000000%d", i)
		devices = append(devices, Device{Name: "sd" + string(rune('b'+i)), Type: "disk", Serial: serial, FSType: "crypto_LUKS", UUID: uuid,
			Children: []Device{{Name: "ubos-" + slot, Type: "crypt", FSType: "xfs", Mounts: []string{healthRoot + "/" + slot}}}})
		slots = append(slots, PoolSlot{Slot: slot, Serial: serial, LUKSUUID: uuid})
	}
	return devices, slots
}

func standardPool(slots []PoolSlot) Pool {
	return Pool{Shape: Shape{Layout: StandardLayout()}, Slots: slots}
}

func without(devices []Device, gone ...int) []Device {
	var out []Device
	for i, d := range devices {
		keep := true
		for _, g := range gone {
			keep = keep && i != g
		}
		if keep {
			out = append(out, d)
		}
	}
	return out
}

func TestPoolHealthCountsTheMountedDisks(t *testing.T) {
	devices, slots := healthPool()
	for _, c := range []struct {
		gone []int
		want PoolState
	}{
		{nil, PoolComplete}, {[]int{4}, PoolReduced}, {[]int{2, 5}, PoolNoReserve},
		{[]int{1, 2, 5}, PoolStopped}, {[]int{0, 1, 2, 3, 4, 5, 6, 7}, PoolStopped},
	} {
		h := CheckPoolHealth(without(devices, c.gone...), standardPool(slots), healthRoot)
		if h.State != c.want || h.Mounted != PoolSlots-len(c.gone) || len(h.Missing) != len(c.gone) {
			t.Fatalf("gone %v: %+v, want %s", c.gone, h, c.want)
		}
		for i, g := range c.gone {
			if want := (MissingSlot{Slot: slots[g].Slot, Serial: slots[g].Serial}); h.Missing[i] != want {
				t.Fatalf("missing %+v, want %+v", h.Missing[i], want)
			}
		}
	}
}

func TestPoolHealthNamesAnAttachedButClosedDisk(t *testing.T) {
	devices, slots := healthPool()
	devices[3].Children = nil
	devices[6].Children[0].Mounts = []string{""}
	h := CheckPoolHealth(devices, standardPool(slots), healthRoot)
	if h.State != PoolNoReserve || len(h.Missing) != 2 || !h.Missing[0].Attached || !h.Missing[1].Attached || h.Missing[1].Slot != "s6" {
		t.Fatalf("health = %+v", h)
	}
	// A disk pulled while mounted leaves only its mapper behind.
	devices, _ = healthPool()
	devices[7] = devices[7].Children[0]
	if h := CheckPoolHealth(devices, standardPool(slots), healthRoot); h.State != PoolReduced || h.Missing[0].Slot != "s7" || h.Missing[0].Attached {
		t.Fatalf("health after pulling s7 = %+v", h)
	}
}

func TestPoolHealthWithoutRecordedSlots(t *testing.T) {
	devices, _ := healthPool()
	h := CheckPoolHealth(without(devices, 4), Pool{}, healthRoot)
	if h.State != PoolReduced || h.Missing[0] != (MissingSlot{Slot: "s4"}) {
		t.Fatalf("health = %+v", h)
	}
	if h := CheckPoolHealth(nil, Pool{}, healthRoot); h.State != PoolUnknown {
		t.Fatalf("a system without any pool disk = %+v", h)
	}
}

func TestPoolHealthIsUnknownWhenContradictory(t *testing.T) {
	devices, slots := healthPool()
	twice := append(without(devices), devices[0])
	foreign, _ := healthPool()
	foreign[2].UUID = "00000000-0000-4000-8000-0000000000ff"
	ninth, _ := healthPool()
	ninth[7].Children[0].Name, ninth[7].Children[0].Mounts = "ubos-s9", []string{healthRoot + "/s9"}
	otherNames := append([]PoolSlot(nil), slots...)
	otherNames[7].Slot = "s9"
	for name, h := range map[string]PoolHealth{
		"same disk twice":       CheckPoolHealth(twice, standardPool(slots), healthRoot),
		"twice without records": CheckPoolHealth(twice, Pool{}, healthRoot),
		"foreign disk in slot":  CheckPoolHealth(foreign, standardPool(slots), healthRoot),
		"slot outside the pool": CheckPoolHealth(ninth, Pool{}, healthRoot),
		"seven recorded slots":  CheckPoolHealth(devices, standardPool(slots[:7]), healthRoot),
		"recorded slot s9":      CheckPoolHealth(devices, standardPool(otherNames), healthRoot),
	} {
		if h.State != PoolUnknown || len(h.Missing) != 0 {
			t.Errorf("%s: %+v", name, h)
		}
	}
}

type healthRunner struct {
	devices []Device
	err     error
}

func (r healthRunner) Run(_ context.Context, _ []byte, name string, _ ...string) ([]byte, error) {
	if name != "lsblk" {
		return nil, errors.New("only observation is allowed")
	}
	out, _ := json.Marshal(map[string]any{"blockdevices": r.devices})
	return out, r.err
}

func TestObservePoolHealth(t *testing.T) {
	ctx := context.Background()
	devices, slots := healthPool()
	r := healthRunner{devices: without(devices, 4)}
	list := filepath.Join(testsupport.TempDir(t), "slots.json")
	if h := ObservePoolHealth(ctx, r, list, healthRoot); h.State != PoolReduced || h.Missing[0].Serial != "" {
		t.Fatalf("without a list: %+v", h)
	}
	if err := WriteSlotList(list, slots); err != nil {
		t.Fatal(err)
	}
	if h := ObservePoolHealth(ctx, r, list, healthRoot); h.State != PoolReduced || h.Missing[0].Serial != "SERIAL-4" {
		t.Fatalf("with a list: %+v", h)
	}
	if h := ObservePoolHealth(ctx, healthRunner{devices: devices, err: errors.New("lsblk")}, list, healthRoot); h.State != PoolUnknown {
		t.Fatalf("failed observation: %+v", h)
	}
	data, err := os.ReadFile(list)
	if err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func() error{
		"writable by others": func() error { return os.Chmod(list, 0o666) },
		"malformed":          func() error { return os.WriteFile(list, data[:len(data)/2], 0o644) },
		"other format": func() error {
			return os.WriteFile(list, []byte(strings.Replace(string(data), slotListFormat, "x", 1)), 0o644)
		},
	} {
		if err := errors.Join(os.Chmod(list, 0o644), change()); err != nil {
			t.Fatal(err)
		}
		if h := ObservePoolHealth(ctx, healthRunner{devices: devices}, list, healthRoot); h.State != PoolUnknown {
			t.Errorf("%s: %+v", name, h)
		}
		if err := errors.Join(os.Chmod(list, 0o644), os.WriteFile(list, data, 0o644)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPublishSlots(t *testing.T) {
	dir := testsupport.TempDir(t)
	pool, list := filepath.Join(dir, "pool.json"), filepath.Join(dir, "slots.json")
	_, slots := healthPool()
	if err := writePool(pool, standardPool(slots)); err != nil {
		t.Fatal(err)
	}
	if err := PublishSlots(pool, list); err != nil {
		t.Fatal(err)
	}
	if got, err := readSlotList(list); err != nil || len(got.Slots) != PoolSlots {
		t.Fatal(got, err)
	}
	if info, err := os.Stat(list); err != nil || info.Mode().Perm() != 0o644 {
		t.Fatal("list is not readable for the web interface", err)
	}
	// A damaged pool file must not leave the old names behind.
	if err := os.WriteFile(pool, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := PublishSlots(pool, list); err == nil {
		t.Fatal("damaged pool file published")
	}
	if _, err := os.Lstat(list); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("outdated list kept")
	}
}
