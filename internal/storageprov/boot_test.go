package storageprov

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func mounted() []Device {
	d := disks()
	d[1].FSType, d[1].UUID = "crypto_LUKS", "aaaaaaaa-1111-2222-3333-444444444444"
	d[1].Children = []Device{{Name: "ubos-s0", Type: "crypt", FSType: "xfs", Mounts: []string{"/mnt/pool/s0"}}}
	d[2].UUID = "bbbbbbbb-1111-2222-3333-444444444444"
	d[2].Children = []Device{{Name: "ubos-s1", Type: "crypt", FSType: "xfs", Mounts: []string{"/mnt/pool/s1"}}}
	return d
}

func bootCfg(t *testing.T) BootConfig {
	dir := t.TempDir()
	return BootConfig{Crypttab: filepath.Join(dir, "crypttab"), Fstab: filepath.Join(dir, "fstab"), MountRoot: "/mnt/pool", KeyDir: "/var/lib/keys"}
}

func TestPersistBootWritesManagedBlockAndKeepsRest(t *testing.T) {
	c := bootCfg(t)
	if err := os.WriteFile(c.Fstab, []byte("/dev/vg/root / xfs defaults 0 0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f := &fake{devices: mounted()}
	for i := 0; i < 2; i++ { // idempotent
		if err := PersistBoot(context.Background(), f, targets, c); err != nil {
			t.Fatal(err)
		}
	}
	if n := strings.Count(strings.Join(f.calls, "\n"), "systemctl daemon-reload"); n != 2 {
		t.Fatalf("daemon-reload ran %d times", n)
	}
	fs, _ := os.ReadFile(c.Fstab)
	ct, _ := os.ReadFile(c.Crypttab)
	if !strings.Contains(string(ct), "luks,nofail,x-systemd.device-timeout=30s") {
		t.Fatalf("crypttab lacks nofail: %q", ct)
	}
	if !strings.HasPrefix(string(fs), "/dev/vg/root / xfs defaults 0 0\n") || strings.Count(string(fs), bootBegin) != 1 {
		t.Fatalf("fstab: %q", fs)
	}
	if !strings.Contains(string(fs), "/dev/mapper/ubos-s1 /mnt/pool/s1 xfs defaults,nofail,x-systemd.device-timeout=5min 0 0") {
		t.Fatalf("slot mounts must wait for the slow parallel unlock:\n%s", fs)
	}
	if !strings.Contains(string(fs), "/dev/mapper/ubos-s1 /mnt/pool/s1 xfs") || !strings.Contains(string(ct), "ubos-s0 UUID=aaaaaaaa-1111-2222-3333-444444444444 /var/lib/keys/ubos-s0.key luks,nofail,x-systemd.device-timeout=30s") {
		t.Fatalf("content: %q %q", fs, ct)
	}
	if info, _ := os.Stat(c.Fstab); info.Mode().Perm() != 0o600 {
		t.Fatal("mode not preserved")
	}
}

func TestPersistBootRefusesWithoutTouchingFiles(t *testing.T) {
	cases := map[string]func([]Device){
		"not mounted":  func(d []Device) { d[2].Children[0].Mounts = nil },
		"wrong mount":  func(d []Device) { d[2].Children[0].Mounts = []string{"/mnt/other"} },
		"wrong mapper": func(d []Device) { d[1].Children[0].Name = "evil" },
		"not luks":     func(d []Device) { d[1].FSType = "" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			c := bootCfg(t)
			d := mounted()
			mutate(d)
			if err := PersistBoot(context.Background(), &fake{devices: d}, targets, c); err == nil {
				t.Fatal("accepted")
			}
			for _, p := range []string{c.Crypttab, c.Fstab} {
				if _, err := os.Stat(p); err == nil {
					t.Fatalf("%s written", p)
				}
			}
		})
	}
	c := bootCfg(t)
	c.Fstab = "fstab"
	if err := PersistBoot(context.Background(), &fake{devices: mounted()}, targets, c); err == nil {
		t.Fatal("relative path accepted")
	}
}

func TestReleaseUnmountsAndClosesOnlyNamedSlots(t *testing.T) {
	f := &fake{devices: mounted()}
	if err := Release(context.Background(), f, targets[:1], "/mnt/pool"); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range f.calls {
		if !strings.HasPrefix(c, "lsblk") {
			got = append(got, c)
		}
	}
	want := []string{"umount /mnt/pool/s0", `systemctl stop systemd-cryptsetup@ubos\x2ds0.service`, "cryptsetup close ubos-s0"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got %v", got)
	}
}

func TestReleaseRefusals(t *testing.T) {
	cases := map[string]func([]Device){
		"not mounted": func(d []Device) { d[1].Children[0].Mounts = nil },
		"wrong mount": func(d []Device) { d[1].Children[0].Mounts = []string{"/mnt/other"} },
		"system disk": func(d []Device) { d[1].Serial = "SYSTEM01" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			d := mounted()
			mutate(d)
			f := &fake{devices: d}
			if err := Release(context.Background(), f, targets[:1], "/mnt/pool"); err == nil {
				t.Fatal("accepted")
			}
			assertNoWrite(t, f)
		})
	}
	f := &fake{devices: mounted(), failOn: "umount"}
	if err := Release(context.Background(), f, targets[:1], "/mnt/pool"); err == nil {
		t.Fatal("busy mount accepted")
	}
	for _, c := range f.calls {
		if strings.HasPrefix(c, "cryptsetup close") {
			t.Fatal("closed mapper after failed umount")
		}
	}
}

func orphaned() []Device {
	d := mounted()
	m := d[1].Children[0]
	d[1].Children = nil
	return append(d, m)
}

func TestReleaseFailedMapperDetachesLazily(t *testing.T) {
	f := &fake{devices: orphaned(), plainUmountFails: true}
	if err := Release(context.Background(), f, targets[:1], "/mnt/pool"); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(f.calls, "|")
	if !strings.Contains(joined, "umount -l /mnt/pool/s0") {
		t.Fatalf("no lazy umount: %v", f.calls)
	}
}

func TestReleaseHealthyBusyMountIsNeverDetachedLazily(t *testing.T) {
	f := &fake{devices: mounted(), plainUmountFails: true}
	if err := Release(context.Background(), f, targets[:1], "/mnt/pool"); err == nil {
		t.Fatal("busy healthy mount accepted")
	}
	for _, c := range f.calls {
		if strings.Contains(c, "umount -l") || strings.HasPrefix(c, "cryptsetup close") {
			t.Fatalf("unexpected %s", c)
		}
	}
}

func TestReleaseOrphanRefusedWhenNamedDiskIsInUseOtherwise(t *testing.T) {
	d := orphaned()
	d[1].FSType = "ext4" // named serial now carries something else
	f := &fake{devices: d}
	if err := Release(context.Background(), f, targets[:1], "/mnt/pool"); err == nil {
		t.Fatal("accepted")
	}
	assertNoWrite(t, f)
}
