package slotdisk

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ur-backupos/internal/slotswitch"
	"ur-backupos/internal/testsupport"

	"golang.org/x/sys/unix"
)

const (
	uuidA = "11111111-1111-1111-1111-111111111111"
	uuidB = "22222222-2222-2222-2222-222222222222"
	menu  = `search --no-floppy --fs-uuid --set=ubos_esp ABCD-1234
menuentry --unrestricted --id slotA 'UrBackupOS slot A' {
  search --no-floppy --fs-uuid --set=root ` + uuidA + `
  linux /boot/vmlinuz root=UUID=` + uuidA + `
}
menuentry --unrestricted --id slotB 'UrBackupOS slot B' {
  search --no-floppy --fs-uuid --set=root ` + uuidB + `
}
`
)

// fixture is a system in slot A on one disk of a fake /sys.
func fixture(t *testing.T) (Disk, string) {
	t.Helper()
	dir := testsupport.TempDir(t)
	put := func(name, data string) {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for n, name := range map[int]string{1: "ESP", 2: "slotA", 3: "slotB", 4: "services"} {
		put(fmt.Sprintf("disk/vda%d/uevent", n), fmt.Sprintf("MAJOR=252\nMINOR=%d\nDEVNAME=vda%d\nDEVTYPE=partition\nPARTN=%d\nPARTNAME=%s\n", n, n, n, name))
	}
	put("grub.cfg", menu)
	put("root/etc/fstab", "UUID="+uuidA+" / xfs defaults 0 1\nUUID=x /srv/ubos xfs defaults 0 2\n")
	put("root/etc/machine-id", strings.Repeat("a", 32)+"\n")
	put("mount/etc/x", "")
	var st unix.Stat_t
	if err := unix.Stat(filepath.Join(dir, "root"), &st); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "sys"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../disk/vda2", filepath.Join(dir, "sys", fmt.Sprintf("%d:%d", unix.Major(uint64(st.Dev)), unix.Minor(uint64(st.Dev))))); err != nil {
		t.Fatal(err)
	}
	return Disk{Sys: filepath.Join(dir, "sys"), Dev: filepath.Join(dir, "dev"), Root: filepath.Join(dir, "root"), GrubCfg: filepath.Join(dir, "grub.cfg"), Mount: filepath.Join(dir, "mount")}, dir
}

func TestInactive(t *testing.T) {
	d, dir := fixture(t)
	s, err := d.Inactive(slotswitch.SlotB)
	if err != nil || s.Device != filepath.Join(dir, "dev/vda3") || s.UUID != uuidB || s.other != uuidA || s.number != unix.Mkdev(252, 3) {
		t.Fatal(s, err)
	}
	if _, err = d.Inactive(slotswitch.SlotA); err == nil {
		t.Fatal("running slot offered for writing")
	}
}

func TestInactiveRefuses(t *testing.T) {
	for name, change := range map[string]func(dir string) error{
		"slot exists twice": func(dir string) error {
			return os.CopyFS(filepath.Join(dir, "disk/vda5"), os.DirFS(filepath.Join(dir, "disk/vda3")))
		},
		"slot missing": func(dir string) error { return os.RemoveAll(filepath.Join(dir, "disk/vda3")) },
		"device name leads elsewhere": func(dir string) error {
			return os.WriteFile(filepath.Join(dir, "disk/vda3/uevent"), []byte("MAJOR=1\nMINOR=1\nDEVNAME=../sda1\nDEVTYPE=partition\nPARTNAME=slotB\n"), 0600)
		},
		"menu without slot": func(dir string) error {
			return os.WriteFile(filepath.Join(dir, "grub.cfg"), []byte(strings.Replace(menu, "slotB ", "slotC ", 1)), 0600)
		},
		"same identity": func(dir string) error {
			return os.WriteFile(filepath.Join(dir, "grub.cfg"), []byte(strings.ReplaceAll(menu, uuidB, uuidA)), 0600)
		},
	} {
		t.Run(name, func(t *testing.T) {
			d, dir := fixture(t)
			if err := change(dir); err != nil {
				t.Fatal(err)
			}
			if s, err := d.Inactive(slotswitch.SlotB); err == nil {
				t.Fatal("accepted", s)
			}
		})
	}
}

func TestOwnFiles(t *testing.T) {
	d, dir := fixture(t)
	s, err := d.Inactive(slotswitch.SlotB)
	if err != nil {
		t.Fatal(err)
	}
	if err = d.ownFiles(s); err != nil {
		t.Fatal(err)
	}
	table, _ := os.ReadFile(filepath.Join(dir, "mount/etc/fstab"))
	if string(table) != "UUID="+uuidB+" / xfs defaults 0 1\nUUID=x /srv/ubos xfs defaults 0 2\n" {
		t.Fatalf("%s", table)
	}
	if d.ownFiles(s) == nil {
		t.Fatal("existing file overwritten")
	}
}

func TestOpenRefusesOtherFiles(t *testing.T) {
	d, dir := fixture(t)
	p := filepath.Join(dir, "plain")
	if err := os.WriteFile(p, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := d.open(Slot{Device: p}); err == nil {
		t.Fatal("regular file accepted as a slot")
	}
}

// Every copy of the image is its own appliance: the image names none, and a
// slot without identity is never the source of an update.
func TestImageHasNoMachineIdentity(t *testing.T) {
	script, err := os.ReadFile("../../scripts/image/build-image.sh")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, found := strings.Cut(string(script), "systemd-machine-id-setup\n")
	empty, pack := strings.Index(rest, `: > "$root/etc/machine-id"`), strings.Index(rest, `" pack --slot`)
	if !found || empty < 0 || pack < empty {
		t.Fatal("the image keeps the identity of its build")
	}
	d, _ := fixture(t)
	s, err := d.Inactive(slotswitch.SlotB)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(d.Root, "etc/machine-id"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if d.ownFiles(s) == nil {
		t.Fatal("copied an empty identity")
	}
}

// A sleeping backup server answers nobody. No key and no command may send the
// image to sleep, the power key still turns it off.
func TestImageNeverSleeps(t *testing.T) {
	script, err := os.ReadFile("../../scripts/image/build-image.sh")
	if err != nil {
		t.Fatal(err)
	}
	text := string(script)
	masked := ""
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, `chroot "$root" systemctl mask sleep.target`) {
			masked = line + " "
		}
	}
	for _, unit := range []string{"sleep", "suspend", "hibernate", "hybrid-sleep", "suspend-then-hibernate"} {
		if !strings.Contains(masked, " "+unit+".target ") {
			t.Errorf("%s.target is not masked", unit)
		}
	}
	for _, key := range []string{
		"HandleSuspendKey", "HandleSuspendKeyLongPress", "HandleHibernateKey", "HandleHibernateKeyLongPress",
		"HandleLidSwitch", "HandleLidSwitchExternalPower", "HandleLidSwitchDocked", "IdleAction",
	} {
		if !strings.Contains(text, `\n`+key+`=ignore\n`) {
			t.Errorf("%s is not ignored", key)
		}
	}
	for _, key := range []string{"AllowSuspend", "AllowHibernation", "AllowSuspendThenHibernate", "AllowHybridSleep"} {
		if !strings.Contains(text, `\n`+key+`=no\n`) {
			t.Errorf("%s is not refused", key)
		}
	}
	if strings.Contains(text, "HandlePowerKey") {
		t.Error("the image changes the power key")
	}
}
