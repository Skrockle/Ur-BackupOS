package storageprov

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// poolFileFixture records the eight mounted fake slots in a pool file, then
// "reboots": every mapper is closed again, key files exist.
func poolFileFixture(t *testing.T) (*poolFake, string, string, string) {
	t.Helper()
	root := t.TempDir()
	mountRoot := filepath.Join(root, "mnt")
	f := newPoolFake(mountRoot)
	keyDir := filepath.Join(root, "keys")
	poolFile := filepath.Join(root, "pool", "pool.json")
	targets := make([]Target, 8)
	for i := range targets {
		targets[i] = Target{Slot: fmt.Sprintf("s%d", i), Serial: fmt.Sprintf("LAB%04d", i)}
	}
	c := BootConfig{PoolFile: poolFile, MountRoot: mountRoot, KeyDir: keyDir}
	if err := PersistBoot(context.Background(), f, targets, c); err != nil {
		t.Fatal(err)
	}
	for _, call := range f.calls {
		if strings.HasPrefix(call, "systemctl") {
			t.Fatal("pool file mode must not reload systemd:", call)
		}
	}
	if err := os.MkdirAll(keyDir, 0o700); err != nil {
		t.Fatal(err)
	}
	for i := range f.disks {
		if f.disks[i].FSType == "crypto_LUKS" {
			f.disks[i].Children = nil
			name := filepath.Join(keyDir, fmt.Sprintf("ubos-s%d.key", i-1))
			if err := os.WriteFile(name, []byte("00"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	f.calls = nil
	return f, poolFile, keyDir, mountRoot
}

func TestPoolFileReplacesCrypttabAndOpensSlotsOneByOne(t *testing.T) {
	f, poolFile, keyDir, mountRoot := poolFileFixture(t)
	if info, err := os.Stat(poolFile); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatal("pool file not private", err)
	}
	pool, err := ReadPool(poolFile)
	slots := pool.Slots
	if err != nil || len(slots) != 8 || slots[0].Slot != "s0" || slots[7].LUKSUUID != "11111117-2222-3333-4444-555555555555" {
		t.Fatalf("pool file %v %v", slots, err)
	}
	res, err := OpenPool(context.Background(), f, poolFile, keyDir, mountRoot)
	if err != nil || len(res.Opened) != 8 || len(res.Failed) != 0 {
		t.Fatalf("open %+v %v", res, err)
	}
	opens := 0
	for _, call := range f.calls {
		if strings.HasPrefix(call, "cryptsetup open") {
			opens++
			if !strings.Contains(call, "--key-file "+keyDir+"/ubos-s") {
				t.Fatal("key file not from the key directory:", call)
			}
		}
		if strings.HasPrefix(call, "cryptsetup luksFormat") || strings.HasPrefix(call, "mkfs") || strings.HasPrefix(call, "umount") || strings.HasPrefix(call, "cryptsetup close") {
			t.Fatal("open must never format, close or unmount:", call)
		}
	}
	if opens != 8 {
		t.Fatalf("%d opens", opens)
	}
	// Idempotent: a second run finds everything in place and does nothing.
	f.calls = nil
	res, err = OpenPool(context.Background(), f, poolFile, keyDir, mountRoot)
	if err != nil || len(res.Present) != 8 || len(res.Opened) != 0 {
		t.Fatalf("second open %+v %v", res, err)
	}
	for _, call := range f.calls {
		if !strings.HasPrefix(call, "lsblk") {
			t.Fatal("second open ran", call)
		}
	}
}

func TestOpenPoolReportsBrokenSlotsAndOpensTheRest(t *testing.T) {
	f, poolFile, keyDir, mountRoot := poolFileFixture(t)
	f.disks = append(f.disks[:4], f.disks[5:]...)                                 // s3 disk gone
	if err := os.Chmod(filepath.Join(keyDir, "ubos-s5.key"), 0o644); err != nil { // s5 key too open
		t.Fatal(err)
	}
	f.disks[1].Children = []Device{{Name: "ubos-s0", Type: "crypt", FSType: "xfs", Mounts: []string{"/elsewhere"}}}
	res, err := OpenPool(context.Background(), f, poolFile, keyDir, mountRoot)
	if err == nil || !strings.Contains(err.Error(), "s0, s3, s5") {
		t.Fatalf("error %v", err)
	}
	if len(res.Opened) != 5 || len(res.Failed) != 3 {
		t.Fatalf("result %+v", res)
	}
	for _, call := range f.calls {
		if strings.Contains(call, "ubos-s5.key") || strings.Contains(call, "umount") {
			t.Fatal("unsafe step:", call)
		}
	}
}

func TestReadPoolFileIsStrict(t *testing.T) {
	_, poolFile, _, _ := poolFileFixture(t)
	good, _ := os.ReadFile(poolFile)
	for name, mutate := range map[string]func() error{
		"wide mode": func() error { return os.Chmod(poolFile, 0o644) },
		"dup uuid": func() error {
			return os.WriteFile(poolFile, []byte(strings.Replace(string(good), "11111111-", "11111110-", 1)), 0o600)
		},
		"bad format": func() error {
			return os.WriteFile(poolFile, []byte(strings.Replace(string(good), poolFileFormat, "other", 1)), 0o600)
		},
		"extra key": func() error {
			return os.WriteFile(poolFile, []byte(strings.Replace(string(good), `"slots"`, `"x": 1, "slots"`, 1)), 0o600)
		},
		"symlink": func() error { _ = os.Remove(poolFile); return os.Symlink("/dev/null", poolFile) },
	} {
		if err := mutate(); err != nil {
			t.Fatal(name, err)
		}
		if _, err := ReadPool(poolFile); err == nil {
			t.Fatalf("%s accepted", name)
		}
		_ = os.Remove(poolFile)
		if err := os.WriteFile(poolFile, good, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}
