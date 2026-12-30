package storageprov

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// poolFake models eight provisioned disks and the commands that change them.
type poolFake struct {
	disks   []Device
	calls   []string
	failOn  string
	dirRoot string
}

func newPoolFake(root string) *poolFake { return newPoolFakeOf(root, 8) }

func newPoolFakeOf(root string, disks int) *poolFake {
	f := &poolFake{dirRoot: root}
	f.disks = append(f.disks, Device{Name: "vda", Type: "disk", Size: 64 << 30, Serial: "SYSTEM01", Children: []Device{{Name: "vda1", Type: "part", Mounts: []string{"/boot"}}}})
	for i := 0; i < disks; i++ {
		f.disks = append(f.disks, Device{
			Name: fmt.Sprintf("vd%c%d", 'b'+i%8, i/8), Type: "disk", Size: 20 << 30, Serial: fmt.Sprintf("LAB%04d", i), FSType: "crypto_LUKS",
			UUID:     fmt.Sprintf("%08d-2222-3333-4444-555555555555", 11111110+i),
			Children: []Device{{Name: fmt.Sprintf("ubos-s%d", i), Type: "crypt", FSType: "xfs", Mounts: []string{filepath.Join(root, fmt.Sprintf("s%d", i))}}},
		})
	}
	return f
}

func (f *poolFake) disk(match func(Device) bool) *Device {
	for i := range f.disks {
		if match(f.disks[i]) {
			return &f.disks[i]
		}
	}
	return nil
}

func (f *poolFake) Run(_ context.Context, _ []byte, name string, args ...string) ([]byte, error) {
	line := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, line)
	if f.failOn != "" && strings.Contains(line, f.failOn) {
		return nil, fmt.Errorf("boom")
	}
	last := ""
	if len(args) > 0 {
		last = args[len(args)-1]
	}
	if name == "cryptsetup" && args[0] == "--version" {
		return []byte("cryptsetup 2.8.1\n"), nil
	}
	if name == "cryptsetup" && args[0] == "luksHeaderBackup" {
		return nil, os.WriteFile(args[3], []byte("header-of-"+args[1]), 0o600)
	}
	switch {
	case name == "lsblk":
		return json.Marshal(map[string]any{"blockdevices": f.disks})
	case name == "umount" && len(args) == 1:
		for i := range f.disks {
			for j := range f.disks[i].Children {
				if len(f.disks[i].Children[j].Mounts) == 1 && f.disks[i].Children[j].Mounts[0] == last {
					f.disks[i].Children[j].Mounts = nil
				}
			}
		}
	case name == "cryptsetup" && args[0] == "close":
		for i := range f.disks {
			if len(f.disks[i].Children) == 1 && f.disks[i].Children[0].Name == last {
				f.disks[i].Children = nil
			}
		}
	case name == "cryptsetup" && args[0] == "luksFormat":
		for i := range f.disks {
			if d := &f.disks[i]; "/dev/"+d.Name == last {
				d.FSType, d.UUID = "crypto_LUKS", fmt.Sprintf("%08d-2222-3333-4444-555555555555", 100000000-i)
			}
		}
	case name == "cryptsetup" && args[0] == "open":
		if d := f.disk(func(d Device) bool { return "/dev/"+d.Name == args[len(args)-2] }); d != nil {
			d.Children = []Device{{Name: last, Type: "crypt"}}
		}
	case name == "mkfs.xfs":
		if d := f.disk(func(d Device) bool { return len(d.Children) == 1 && "/dev/mapper/"+d.Children[0].Name == last }); d != nil {
			d.Children[0].FSType = "xfs"
		}
	case name == "mount":
		if d := f.disk(func(d Device) bool { return len(d.Children) == 1 && "/dev/mapper/"+d.Children[0].Name == args[0] }); d != nil {
			d.Children[0].Mounts = []string{last}
		}
	}
	return nil, nil
}

func resetRequest(t *testing.T, f *poolFake) ResetRequest {
	t.Helper()
	dir := t.TempDir()
	members, err := PoolMembers(f.disks, f.dirRoot)
	if err != nil || len(members) != 8 {
		t.Fatal("members", len(members), err)
	}
	for _, p := range []string{"crypttab", "fstab"} {
		if err := os.WriteFile(filepath.Join(dir, p), []byte("# system\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return ResetRequest{Digest: ResetDigest(members), Service: "rustfs.service", MountRoot: f.dirRoot, KeyDir: filepath.Join(dir, "keys"), Crypttab: filepath.Join(dir, "crypttab"), Fstab: filepath.Join(dir, "fstab")}
}

func TestResetRebuildsTheSameEightDisksInOrder(t *testing.T) {
	f := newPoolFake("/mnt/pool")
	req := resetRequest(t, f)
	res, err := Reset(context.Background(), f, req)
	if err != nil || res.Step != "done" || !res.BundleRequired || len(res.Slots) != 8 {
		t.Fatal(res, err)
	}
	stop, release, format, start := -1, -1, -1, -1
	for i, c := range f.calls {
		switch {
		case strings.HasPrefix(c, "systemctl stop rustfs.service"):
			stop = i
		case strings.HasPrefix(c, "umount") && release < 0:
			release = i
		case strings.Contains(c, "luksFormat") && format < 0:
			format = i
		case strings.HasPrefix(c, "systemctl start rustfs.service"):
			start = i
		}
	}
	if !(stop >= 0 && stop < release && release < format && format < start) {
		t.Fatal("wrong order", stop, release, format, start)
	}
	for _, c := range f.calls {
		if strings.Contains(c, "vda") && (strings.Contains(c, "luksFormat") || strings.Contains(c, "mkfs")) {
			t.Fatal("touched the system disk")
		}
	}
	if m, err := PoolMembers(f.disks, f.dirRoot); err != nil || len(m) != 8 || m[0].UUID != "99999999-2222-3333-4444-555555555555" {
		t.Fatal("pool not rebuilt", m, err)
	}
}

func TestResetRefusesStalePlanWrongServiceAndMissingMembers(t *testing.T) {
	f := newPoolFake("/mnt/pool")
	req := resetRequest(t, f)
	bad := req
	bad.Digest = strings.Repeat("a", 64)
	if _, err := Reset(context.Background(), f, bad); err == nil {
		t.Fatal("stale digest accepted")
	}
	bad = req
	bad.Service = "x; reboot"
	if _, err := Reset(context.Background(), f, bad); err == nil {
		t.Fatal("bad service accepted")
	}
	f.disks[3].Children = nil // one member lost: only seven observed
	if _, err := Reset(context.Background(), f, req); err == nil {
		t.Fatal("reset with a missing member")
	}
	for _, c := range f.calls {
		if !strings.HasPrefix(c, "lsblk") {
			t.Fatal("ran a command before all checks passed:", c)
		}
	}
}

func TestResetStopsAtFirstFailureAndNeverRestartsTheService(t *testing.T) {
	for _, failOn := range []string{"umount /mnt/pool/s3", "luksFormat", "mkfs.xfs"} {
		f := newPoolFake("/mnt/pool")
		req := resetRequest(t, f)
		f.failOn = failOn
		res, err := Reset(context.Background(), f, req)
		if err == nil || res.Step == "done" {
			t.Fatal("failure hidden", failOn)
		}
		for _, c := range f.calls {
			if strings.HasPrefix(c, "systemctl start") {
				t.Fatal("service started after failure", failOn)
			}
		}
	}
}

func TestResetBundleArgumentsComeTogetherAndAFailedBundleKeepsTheFlag(t *testing.T) {
	f := newPoolFake("/mnt/pool")
	req := resetRequest(t, f)
	half := req
	half.Recipient = "age1" + strings.Repeat("q", 58)
	if _, err := Reset(context.Background(), f, half); err == nil {
		t.Fatal("recipient without output path accepted")
	}
	for _, c := range f.calls {
		if !strings.HasPrefix(c, "lsblk") {
			t.Fatal("ran a command before validation", c)
		}
	}
	req.Recipient, req.BundleOut = "age1"+strings.Repeat("q", 58), filepath.Join(t.TempDir(), "b.age")
	res, err := Reset(context.Background(), f, req)
	if err == nil || res.Step != "done-without-bundle" || !res.BundleRequired {
		t.Fatal("a failed bundle must be reported and keep the flag", res, err)
	}
}
