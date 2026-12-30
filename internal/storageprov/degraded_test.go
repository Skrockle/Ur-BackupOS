package storageprov

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// slotFake derives the slot directories from the fake disks and records the
// placeholders, so a returned disk covers its placeholder as on the host.
type slotFake struct {
	pool   *poolFake
	placed map[string]bool
	fail   bool
}

func (s *slotFake) Facts(path string) (SlotFacts, error) {
	for i, d := range s.pool.disks {
		if len(d.Children) == 1 && slices.Contains(d.Children[0].Mounts, path) {
			return SlotFacts{Mounted: true, Dev: uint64(100 + i), FS: "xfs"}, nil
		}
	}
	if s.placed[path] {
		return SlotFacts{Mounted: true, Dev: 7, FS: "tmpfs", Immutable: true, Empty: true}, nil
	}
	return SlotFacts{Dev: 1, FS: "xfs"}, nil
}

func (s *slotFake) Placeholder(_ context.Context, _ Runner, path string) error {
	if s.fail {
		return errors.New("refused")
	}
	s.placed[path] = true
	return nil
}

func unplug(f *poolFake, slots ...int) []Device {
	var gone []Device
	for i := len(slots) - 1; i >= 0; i-- {
		n := slots[i] + 1 // disk 0 is the system disk
		gone = append(gone, f.disks[n])
		f.disks = append(f.disks[:n:n], f.disks[n+1:]...)
	}
	return gone
}

func TestStartPoolWithMissingDisks(t *testing.T) {
	for _, tc := range []struct {
		name     string
		gone     []int
		degraded bool
	}{
		{"seven", []int{4}, true}, {"six", []int{2, 5}, true}, {"five", []int{1, 2, 5}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, file, keys, root := poolFileFixture(t)
			sys := &slotFake{pool: f, placed: map[string]bool{}}
			gone := unplug(f, tc.gone...)
			res, err := StartPool(context.Background(), f, sys, file, keys, root, PoolStart{})
			if err == nil || res.Degraded != tc.degraded || len(res.Missing) != len(tc.gone) {
				t.Fatalf("start %+v %v", res, err)
			}
			missing, cerr := CheckSlots(sys, StandardLayout(), root)
			if (cerr == nil) != tc.degraded {
				t.Fatalf("check %v %v", missing, cerr)
			}
			if !tc.degraded {
				if len(sys.placed) != 0 {
					t.Fatal("placeholders without enough disks", sys.placed)
				}
				return
			}
			if len(missing) != len(tc.gone) || len(sys.placed) != len(tc.gone) {
				t.Fatal("placeholders", missing, sys.placed)
			}
			// The disks return: mounted over the placeholder, nothing unmounted.
			f.disks = append(f.disks, gone...)
			f.calls = nil
			res, err = StartPool(context.Background(), f, sys, file, keys, root, PoolStart{Grace: time.Hour, Step: time.Hour})
			if err != nil || res.Degraded || len(res.Opened) != len(tc.gone) {
				t.Fatalf("return %+v %v", res, err)
			}
			for _, call := range f.calls {
				if strings.HasPrefix(call, "umount") {
					t.Fatal("placeholder removed:", call)
				}
			}
			if missing, err := CheckSlots(sys, StandardLayout(), root); err != nil || len(missing) != 0 {
				t.Fatal("after return", missing, err)
			}
		})
	}
}

func TestStartPoolWaitsForALateDisk(t *testing.T) {
	f, file, keys, root := poolFileFixture(t)
	sys := &slotFake{pool: f, placed: map[string]bool{}}
	gone := unplug(f, 3)
	late := &lateDisk{poolFake: f, after: 3, disk: gone[0]}
	res, err := StartPool(context.Background(), late, sys, file, keys, root, PoolStart{Grace: time.Minute, Step: time.Millisecond})
	if err != nil || res.Degraded || len(sys.placed) != 0 {
		t.Fatalf("late disk %+v %v %v", res, err, sys.placed)
	}
}

// lateDisk shows the missing disk from the n-th observation on.
type lateDisk struct {
	*poolFake
	after int
	disk  Device
}

func (l *lateDisk) Run(ctx context.Context, in []byte, name string, args ...string) ([]byte, error) {
	if name == "lsblk" {
		if l.after--; l.after == 0 {
			l.disks = append(l.disks, l.disk)
		}
	}
	return l.poolFake.Run(ctx, in, name, args...)
}

// Only an absent disk counts as missing. Everything unclear stays closed.
func TestStartPoolStaysClosedWhenASlotIsUnclear(t *testing.T) {
	cases := map[string]func(*poolFake, string){
		"key missing":    func(_ *poolFake, keys string) { _ = os.Remove(filepath.Join(keys, "ubos-s5.key")) },
		"unlock fails":   func(f *poolFake, _ string) { f.failOn = "ubos-s5.key" },
		"mount fails":    func(f *poolFake, _ string) { f.failOn = "mount /dev/mapper/ubos-s5" },
		"open elsewhere": func(f *poolFake, _ string) { f.disks[5].Children = []Device{{Name: "other", Type: "crypt"}} },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			f, file, keys, root := poolFileFixture(t)
			sys := &slotFake{pool: f, placed: map[string]bool{}}
			unplug(f, 1)
			change(f, keys)
			res, err := StartPool(context.Background(), f, sys, file, keys, root, PoolStart{})
			if err == nil || res.Degraded || len(sys.placed) != 0 {
				t.Fatalf("%+v %v %v", res, err, sys.placed)
			}
		})
	}
	t.Run("placeholder fails", func(t *testing.T) {
		f, file, keys, root := poolFileFixture(t)
		unplug(f, 1)
		res, err := StartPool(context.Background(), f, &slotFake{pool: f, placed: map[string]bool{}, fail: true}, file, keys, root, PoolStart{})
		if err == nil || res.Degraded {
			t.Fatalf("%+v %v", res, err)
		}
	})
}

type factList []SlotFacts

func (l factList) Facts(path string) (SlotFacts, error) {
	return l[path[len(path)-1]-'0'], nil
}
func (factList) Placeholder(context.Context, Runner, string) error { return nil }

func TestCheckSlotsRefusesAnythingButDisksAndPlaceholders(t *testing.T) {
	full := func() factList {
		l := make(factList, 8)
		for i := range l {
			l[i] = SlotFacts{Mounted: true, Dev: uint64(10 + i), FS: "xfs"}
		}
		return l
	}
	if missing, err := CheckSlots(full(), StandardLayout(), "/mnt/p"); err != nil || len(missing) != 0 {
		t.Fatal(missing, err)
	}
	for name, bad := range map[string]SlotFacts{
		"bare directory":        {Dev: 1, FS: "xfs"},
		"absent":                {},
		"writable tmpfs":        {Mounted: true, Dev: 9, FS: "tmpfs", Empty: true},
		"tmpfs with content":    {Mounted: true, Dev: 9, FS: "tmpfs", Immutable: true},
		"foreign filesystem":    {Mounted: true, Dev: 9, FS: "other"},
		"same volume as slot 0": {Mounted: true, Dev: 10, FS: "xfs"},
	} {
		l := full()
		l[6] = bad
		if _, err := CheckSlots(l, StandardLayout(), "/mnt/p"); err == nil {
			t.Error("accepted:", name)
		}
	}
	if _, err := CheckSlots(full(), StandardLayout(), "mnt"); err == nil {
		t.Error("relative root accepted")
	}
}
