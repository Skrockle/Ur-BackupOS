// Package slotdisk writes a release into the inactive system slot. It finds the
// slot next to the running one on the same disk, never by a name that another
// disk could carry as well, and it is the only place that formats a slot.
package slotdisk

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"ur-backupos/internal/slotimage"
	"ur-backupos/internal/slotswitch"

	"golang.org/x/sys/unix"
)

// Disk holds the paths of one appliance; New fills in the real ones.
type Disk struct {
	Sys     string // /sys/dev/block
	Dev     string // /dev
	Root    string // running system, /
	GrubCfg string
	Mount   string // private mount point
	Format  func(ctx context.Context, device, label, uuid string) error
}

func New(mount string) Disk {
	return Disk{Sys: "/sys/dev/block", Dev: "/dev", Root: "/", GrubCfg: "/boot/efi/EFI/rocky/grub.cfg", Mount: mount, Format: format}
}

func format(ctx context.Context, device, label, uuid string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/sbin/mkfs.xfs", "-f", "-q", "-L", label, "-m", "uuid="+uuid, device)
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin", "LC_ALL=C"}
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("format slot: %.300s", out)
	}
	return nil
}

// Slot is the inactive slot: its device and the identity grub.cfg expects.
type Slot struct {
	Name   slotswitch.Slot
	Device string
	UUID   string
	other  string // identity of the running slot
	number uint64
}

// Inactive finds the partition of slot beside the running one.
func (d Disk) Inactive(slot slotswitch.Slot) (Slot, error) {
	if slot != slotswitch.SlotA && slot != slotswitch.SlotB {
		return Slot{}, errors.New("unknown slot")
	}
	var st unix.Stat_t
	if err := unix.Stat(d.Root, &st); err != nil {
		return Slot{}, err
	}
	own, err := filepath.EvalSymlinks(filepath.Join(d.Sys, fmt.Sprintf("%d:%d", unix.Major(uint64(st.Dev)), unix.Minor(uint64(st.Dev)))))
	if err != nil {
		return Slot{}, errors.New("running slot has no block device")
	}
	if partition(own)["PARTNAME"] != "slot"+string(slot.Other()) {
		return Slot{}, errors.New("running system is not in the other slot")
	}
	siblings, err := os.ReadDir(filepath.Dir(own))
	if err != nil {
		return Slot{}, err
	}
	var found map[string]string
	for _, s := range siblings {
		if p := partition(filepath.Join(filepath.Dir(own), s.Name())); s.IsDir() && p["DEVTYPE"] == "partition" && p["PARTNAME"] == "slot"+string(slot) {
			if found != nil {
				return Slot{}, errors.New("slot exists twice")
			}
			found = p
		}
	}
	name := found["DEVNAME"]
	if name == "" || name != filepath.Base(name) {
		return Slot{}, errors.New("slot partition missing")
	}
	out := Slot{Name: slot, Device: filepath.Join(d.Dev, name)}
	var major, minor uint32
	if n, err := fmt.Sscan(found["MAJOR"]+" "+found["MINOR"], &major, &minor); n != 2 || err != nil {
		return Slot{}, errors.New("slot partition has no number")
	}
	out.number = unix.Mkdev(major, minor)
	cfg, err := os.ReadFile(d.GrubCfg)
	if err != nil {
		return Slot{}, errors.New("boot menu unreadable")
	}
	if out.UUID, err = identity(string(cfg), slot); err != nil {
		return Slot{}, err
	}
	if out.other, err = identity(string(cfg), slot.Other()); err != nil {
		return Slot{}, err
	}
	if out.UUID == out.other {
		return Slot{}, errors.New("both slots have the same identity")
	}
	return out, nil
}

func partition(sys string) map[string]string {
	data, _ := os.ReadFile(filepath.Join(sys, "uevent"))
	out := map[string]string{}
	for line := range strings.Lines(string(data)) {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			out[k] = v
		}
	}
	return out
}

// The boot menu finds a slot by its file system identity, so a rewritten slot
// must keep it.
var menuRoot = regexp.MustCompile(`(?m)^\s*search .*--fs-uuid --set=root ([0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12})\s*$`)

func identity(cfg string, slot slotswitch.Slot) (string, error) {
	_, entry, ok := strings.Cut(cfg, "--id slot"+string(slot)+" ")
	entry, _, closed := strings.Cut(entry, "\n}")
	found := menuRoot.FindAllStringSubmatch(entry, -1)
	if !ok || !closed || len(found) != 1 {
		return "", errors.New("boot menu does not name the slot")
	}
	return found[0][1], nil
}

// open holds the device exclusively: this fails while it is mounted anywhere.
func (d Disk) open(s Slot) (*os.File, error) {
	f, err := os.OpenFile(s.Device, os.O_RDWR|unix.O_EXCL|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, fmt.Errorf("slot is in use: %w", err)
	}
	var st unix.Stat_t
	if err = unix.Fstat(int(f.Fd()), &st); err != nil || st.Mode&unix.S_IFMT != unix.S_IFBLK || uint64(st.Rdev) != s.number {
		f.Close()
		return nil, errors.New("slot device changed")
	}
	return f, nil
}

// Write formats the slot, unpacks the archive and adds the slot's own files. It
// returns the manifest. The slot is unusable after an error. A small archive
// takes its missing files from the running slot.
func (d Disk) Write(ctx context.Context, s Slot, archive io.Reader, digest string, limit int64, small bool) (manifest []byte, err error) {
	f, err := d.open(s)
	if err != nil {
		return nil, err
	}
	base := ""
	if small {
		base = d.Root
	}
	// mkfs opens the device exclusively itself.
	if err = f.Close(); err != nil {
		return nil, err
	}
	if err = d.Format(ctx, s.Device, "ubos-slot-"+strings.ToLower(string(s.Name)), s.UUID); err != nil {
		return nil, err
	}
	err = d.mounted(s, 0, func() error {
		if manifest, err = slotimage.Unpack(ctx, archive, d.Mount, base, digest, limit); err != nil {
			return err
		}
		if err = d.ownFiles(s); err != nil {
			return err
		}
		dir, err := os.Open(d.Mount)
		if err != nil {
			return err
		}
		defer dir.Close()
		return unix.Syncfs(int(dir.Fd()))
	})
	return manifest, err
}

// CheckBase asks whether the running slot has every file that a small archive
// leaves out.
func (d Disk) CheckBase(ctx context.Context, archive io.Reader, digest string) error {
	return slotimage.CheckBase(ctx, archive, d.Root, digest)
}

// Verify reads the slot again from a fresh read-only mount.
func (d Disk) Verify(ctx context.Context, s Slot, manifest []byte) error {
	return d.mounted(s, unix.MS_RDONLY, func() error {
		if err := slotimage.Verify(ctx, d.Mount, manifest); err != nil {
			return err
		}
		have, err := os.ReadFile(filepath.Join(d.Mount, "etc/fstab"))
		if err != nil {
			return err
		}
		want, err := d.fstab(s)
		if err != nil || string(have) != want {
			return errors.New("slot mounts the wrong file systems")
		}
		return nil
	})
}

func (d Disk) mounted(s Slot, flags uintptr, use func() error) (err error) {
	if err = os.MkdirAll(d.Mount, 0o700); err != nil {
		return err
	}
	if err = unix.Mount(s.Device, d.Mount, "xfs", flags|unix.MS_NODEV|unix.MS_NOSUID|unix.MS_NOEXEC, ""); err != nil {
		return fmt.Errorf("mount slot: %w", err)
	}
	defer func() {
		if e := unix.Unmount(d.Mount, 0); e != nil {
			err = errors.Join(err, fmt.Errorf("unmount slot: %w", e))
		}
	}()
	var st unix.Stat_t
	if err = unix.Stat(d.Mount, &st); err != nil || uint64(st.Dev) != s.number {
		return errors.New("another file system appeared in the slot")
	}
	return use()
}

// fstab is the running one with the other root file system.
func (d Disk) fstab(s Slot) (string, error) {
	data, err := os.ReadFile(filepath.Join(d.Root, "etc/fstab"))
	if err != nil {
		return "", err
	}
	own := "UUID=" + s.other + " / "
	if strings.Count("\n"+string(data), "\n"+own) != 1 {
		return "", errors.New("mount table does not name the running slot")
	}
	return strings.Replace(string(data), own, "UUID="+s.UUID+" / ", 1), nil
}

// ownFiles writes mount table and machine identity with the attributes they
// have in the running slot. The identity stays the same: it is one appliance.
func (d Disk) ownFiles(s Slot) error {
	table, err := d.fstab(s)
	if err != nil {
		return err
	}
	id, err := os.ReadFile(filepath.Join(d.Root, "etc/machine-id"))
	if err != nil || len(strings.TrimSpace(string(id))) != 32 {
		return errors.New("machine identity unreadable")
	}
	for name, data := range map[string]string{"etc/fstab": table, "etc/machine-id": string(id)} {
		from, to := filepath.Join(d.Root, name), filepath.Join(d.Mount, name)
		info, err := os.Lstat(from)
		if err != nil || !info.Mode().IsRegular() {
			return errors.New("running slot lacks its own files")
		}
		f, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL|unix.O_NOFOLLOW, 0o600)
		if err != nil {
			return err
		}
		_, err = f.WriteString(data)
		label := make([]byte, 1024)
		if n, e := unix.Lgetxattr(from, "security.selinux", label); e == nil && n > 0 {
			err = errors.Join(err, unix.Fsetxattr(int(f.Fd()), "security.selinux", label[:n], 0))
		}
		if err = errors.Join(err, f.Chmod(info.Mode().Perm()), f.Sync(), f.Close()); err != nil {
			return err
		}
	}
	return nil
}
