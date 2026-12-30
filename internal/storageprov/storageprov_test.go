package storageprov

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type fake struct {
	devices          []Device
	calls            []string
	stdins           []string
	failOn           string
	last             string
	plainUmountFails bool
	headerSize       int
	testFailsFor     string
	failAdd          bool
	kdf              string // of key slot 2, argon2id if empty
	mutate           func(call int)
}

func (f *fake) Run(_ context.Context, stdin []byte, name string, args ...string) ([]byte, error) {
	f.calls = append(f.calls, name+" "+strings.Join(args, " "))
	f.stdins = append(f.stdins, string(stdin))
	if name == "lsblk" {
		if f.mutate != nil {
			f.mutate(len(f.calls))
		}
		return json.Marshal(map[string]any{"blockdevices": f.devices})
	}
	if name == "cryptsetup" && len(args) > 0 && args[0] == "luksFormat" {
		f.last = args[len(args)-1]
	}
	if name == "cryptsetup" && len(args) > 1 && args[0] == "open" && args[1] == "--test-passphrase" {
		if f.testFailsFor != "" && strings.Contains(strings.Join(args, " "), f.testFailsFor) {
			return nil, errors.New("no key available")
		}
		return []byte("Key slot 2 unlocked.\nCommand successful.\n"), nil
	}
	if name == "cryptsetup" && len(args) > 0 && args[0] == "luksDump" {
		return []byte(`{"keyslots":{"2":{"kdf":{"type":"` + cmp.Or(f.kdf, "argon2id") + `"}}}}`), nil
	}
	if name == "cryptsetup" && len(args) > 0 && args[0] == "luksAddKey" && f.failAdd {
		return nil, errors.New("add failed")
	}
	if name == "cryptsetup" && len(args) == 1 && args[0] == "--version" {
		return []byte("cryptsetup 2.8.1\n"), nil
	}
	if name == "cryptsetup" && len(args) > 3 && args[0] == "luksHeaderBackup" {
		body := []byte("header-of-" + args[1])
		if f.headerSize > 0 {
			body = make([]byte, f.headerSize)
			_, _ = rand.Read(body)
		}
		if err := os.WriteFile(args[3], body, 0o600); err != nil {
			return nil, err
		}
		return nil, nil
	}
	if name == "mount" {
		for i := range f.devices {
			if "/dev/"+f.devices[i].Name == f.last {
				f.devices[i].Mounts = []string{args[len(args)-1]}
			}
		}
	}
	if f.plainUmountFails && name == "umount" && len(args) == 1 {
		return nil, errors.New("target is busy")
	}
	if name == f.failOn {
		return nil, errors.New("boom")
	}
	return nil, nil
}

func disks() []Device {
	return []Device{
		{Name: "vda", Type: "disk", Size: 64 << 30, Serial: "SYSTEM01", Children: []Device{{Name: "vda1", Type: "part", Mounts: []string{"/boot"}}}},
		{Name: "vdb", Type: "disk", Size: 20 << 30, Serial: "LAB0001"},
		{Name: "vdc", Type: "disk", Size: 20 << 30, Serial: "LAB0002", FSType: "crypto_LUKS", UUID: "11111111-2222-3333-4444-555555555555"},
	}
}

var targets = []Target{{Slot: "s0", Serial: "LAB0001"}, {Slot: "s1", Serial: "LAB0002"}}

func TestPlanClassifiesAndDigestIsStable(t *testing.T) {
	a, err := BuildPlan(disks(), targets)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := BuildPlan(disks(), []Target{targets[1], targets[0]})
	if a.Digest != b.Digest || a.Slots[0].Disposition != Blank || a.Slots[1].Disposition != OldLUKS {
		t.Fatalf("%+v %+v", a, b)
	}
}

func TestPlanRefusals(t *testing.T) {
	cases := map[string]func([]Device) []Target{
		"system disk":    func([]Device) []Target { return []Target{{Slot: "s0", Serial: "SYSTEM01"}} },
		"unknown serial": func([]Device) []Target { return []Target{{Slot: "s0", Serial: "NOPE0000"}} },
		"bad slot":       func([]Device) []Target { return []Target{{Slot: "../x", Serial: "LAB0001"}} },
		"duplicate serial": func([]Device) []Target {
			return []Target{{Slot: "s0", Serial: "LAB0001"}, {Slot: "s1", Serial: "LAB0001"}}
		},
	}
	for name, mk := range cases {
		if _, err := BuildPlan(disks(), mk(nil)); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	d := disks()
	d[1].Mounts = []string{"/mnt/x"}
	if _, err := BuildPlan(d, targets[:1]); err == nil {
		t.Error("mounted disk accepted")
	}
	d = disks()
	d[1].Children = []Device{{Name: "vdb1", Type: "part"}}
	if _, err := BuildPlan(d, targets[:1]); err == nil {
		t.Error("partitioned disk accepted")
	}
	d = disks()
	d[1].FSType = "ext4"
	if _, err := BuildPlan(d, targets[:1]); err == nil {
		t.Error("foreign filesystem accepted")
	}
	d = disks()
	d[1].PTType = "gpt"
	if _, err := BuildPlan(d, targets[:1]); err == nil {
		t.Error("disk with partition table accepted")
	}
	d = disks()
	d[2].Children = []Device{{Name: "ubos-s9", Type: "crypt"}}
	if _, err := BuildPlan(d, targets[1:]); err == nil {
		t.Error("open mapper accepted")
	}
	d = disks()
	d = append(d, d[1])
	if _, err := BuildPlan(d, targets[:1]); err == nil {
		t.Error("ambiguous serial accepted")
	}
}

func conf(t *testing.T, plan Plan) Confirmation {
	root := t.TempDir()
	return Confirmation{Digest: plan.Digest, OldLUKS: map[string]string{"s1": "11111111-2222-3333-4444-555555555555"},
		MountRoot: filepath.Join(root, "pool"), KeyDir: filepath.Join(root, "keys")}
}

func TestApplyProvisionsAndKeepsKeyOutOfArgv(t *testing.T) {
	f := &fake{devices: disks()}
	plan, _ := BuildPlan(f.devices, targets)
	c := conf(t, plan)
	if _, err := Apply(context.Background(), f, targets, c); err != nil {
		t.Fatal(err)
	}
	keyBytes, err := os.ReadFile(filepath.Join(c.KeyDir, "ubos-s0.key"))
	if err != nil || len(keyBytes) != 128 {
		t.Fatalf("key file: %v %d", err, len(keyBytes))
	}
	fi, _ := os.Stat(filepath.Join(c.KeyDir, "ubos-s0.key"))
	if fi.Mode().Perm() != 0o600 {
		t.Fatal("key mode")
	}
	formatted := 0
	for i, call := range f.calls {
		if strings.Contains(call, string(keyBytes)) {
			t.Fatal("key leaked into argv")
		}
		if strings.HasPrefix(call, "cryptsetup luksFormat") {
			formatted++
			if !strings.Contains(call, "/dev/vdb") && !strings.Contains(call, "/dev/vdc") || strings.Contains(call, "vda") {
				t.Fatalf("unexpected device %s", call)
			}
			if f.stdins[i] == "" {
				t.Fatal("key not passed on stdin")
			}
		}
	}
	if formatted != 2 {
		t.Fatalf("formatted %d", formatted)
	}
}

func TestApplyRefusals(t *testing.T) {
	plan, _ := BuildPlan(disks(), targets)
	t.Run("digest mismatch", func(t *testing.T) {
		f := &fake{devices: disks()}
		c := conf(t, plan)
		c.Digest = strings.Repeat("0", 64)
		if _, err := Apply(context.Background(), f, targets, c); err == nil {
			t.Fatal("accepted")
		}
		assertNoWrite(t, f)
	})
	t.Run("old luks unconfirmed", func(t *testing.T) {
		f := &fake{devices: disks()}
		c := conf(t, plan)
		c.OldLUKS = nil
		if _, err := Apply(context.Background(), f, targets, c); err == nil {
			t.Fatal("accepted")
		}
		assertNoWrite(t, f)
	})
	t.Run("wrong uuid confirmation", func(t *testing.T) {
		f := &fake{devices: disks()}
		c := conf(t, plan)
		c.OldLUKS = map[string]string{"s1": "99999999-2222-3333-4444-555555555555"}
		if _, err := Apply(context.Background(), f, targets, c); err == nil {
			t.Fatal("accepted")
		}
		assertNoWrite(t, f)
	})
	t.Run("state changes between slots", func(t *testing.T) {
		f := &fake{devices: disks()}
		f.mutate = func(call int) {
			if call >= 8 { // second slot observation: disk is now mounted
				f.devices[2].Mounts = []string{"/mnt/oops"}
			}
		}
		c := conf(t, plan)
		if _, err := Apply(context.Background(), f, targets, c); err == nil {
			t.Fatal("accepted")
		}
		for _, call := range f.calls {
			if strings.HasPrefix(call, "cryptsetup luksFormat") && strings.Contains(call, "/dev/vdc") {
				t.Fatal("wrote to a disk that became used")
			}
		}
	})
	t.Run("command failure stops", func(t *testing.T) {
		f := &fake{devices: disks(), failOn: "mkfs.xfs"}
		c := conf(t, plan)
		if _, err := Apply(context.Background(), f, targets, c); err == nil {
			t.Fatal("accepted")
		}
		for _, call := range f.calls {
			if strings.HasPrefix(call, "mount ") {
				t.Fatal("mounted after failed mkfs")
			}
		}
	})
}

func assertNoWrite(t *testing.T, f *fake) {
	t.Helper()
	for _, call := range f.calls {
		if !strings.HasPrefix(call, "lsblk") {
			t.Fatalf("write command ran: %s", call)
		}
	}
}

func TestApplyArchivesExistingKeyOfReplacedSlot(t *testing.T) {
	f := &fake{devices: disks()}
	plan, _ := BuildPlan(f.devices, targets)
	c := conf(t, plan)
	if err := os.MkdirAll(c.KeyDir, 0o700); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(c.KeyDir, "ubos-s1.key")
	if err := os.WriteFile(old, []byte("old-secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(context.Background(), f, targets, c); err != nil {
		t.Fatal(err)
	}
	kept, err := os.ReadFile(old + ".old")
	if err != nil || string(kept) != "old-secret" {
		t.Fatalf("old key not archived: %v %q", err, kept)
	}
	fresh, _ := os.ReadFile(old)
	if len(fresh) != 128 {
		t.Fatal("new key missing")
	}
}
