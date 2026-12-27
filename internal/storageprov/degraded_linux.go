package storageprov

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// fsImmutable is FS_IMMUTABLE_FL from linux/fs.h.
const fsImmutable = 0x10

// HostSlots is the SlotSystem of the running Linux system.
type HostSlots struct{}

func (HostSlots) Facts(path string) (SlotFacts, error) {
	var f SlotFacts
	d, err := openSlotDir(path)
	if errors.Is(err, os.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		return f, err
	}
	defer d.Close()
	var st, up unix.Stat_t
	var fs unix.Statfs_t
	fd := int(d.Fd())
	if err := unix.Fstat(fd, &st); err != nil {
		return f, err
	}
	if err := unix.Stat(filepath.Dir(path), &up); err != nil {
		return f, err
	}
	if err := unix.Fstatfs(fd, &fs); err != nil {
		return f, err
	}
	f.Dev = uint64(st.Dev)
	f.Mounted = st.Dev != up.Dev
	switch int64(fs.Type) {
	case unix.XFS_SUPER_MAGIC:
		f.FS = "xfs"
	case unix.TMPFS_MAGIC:
		f.FS = "tmpfs"
		flags, err := unix.IoctlGetInt(fd, unix.FS_IOC_GETFLAGS)
		if err != nil {
			return f, err
		}
		f.Immutable = flags&fsImmutable != 0
		names, err := d.Readdirnames(1)
		if err != nil && !errors.Is(err, io.EOF) {
			return f, err
		}
		f.Empty = len(names) == 0
	default:
		f.FS = "other"
	}
	return f, nil
}

// Placeholder never touches a directory that already carries a mount, except
// to finish a placeholder whose immutable flag is still missing.
func (h HostSlots) Placeholder(ctx context.Context, r Runner, path string) error {
	if _, err := r.Run(ctx, nil, "mkdir", "-p", path); err != nil {
		return errors.New("mkdir failed")
	}
	f, err := h.Facts(path)
	if err != nil {
		return err
	}
	if !f.Mounted {
		// One inode (the root itself) and no permission bits: even before the
		// flag is set no file can be created here.
		if _, err := r.Run(ctx, nil, "mount", "-t", "tmpfs", "-o", "size=4k,nr_inodes=1,mode=0,nosuid,nodev,noexec", "ubos-missing", path); err != nil {
			return errors.New("mount failed")
		}
	} else if f.FS != "tmpfs" || !f.Empty {
		return errors.New("another filesystem is mounted there")
	}
	d, err := openSlotDir(path)
	if err != nil {
		return err
	}
	defer d.Close()
	var fs unix.Statfs_t
	if err := unix.Fstatfs(int(d.Fd()), &fs); err != nil || int64(fs.Type) != unix.TMPFS_MAGIC {
		return errors.New("placeholder is not in place")
	}
	flags, err := unix.IoctlGetInt(int(d.Fd()), unix.FS_IOC_GETFLAGS)
	if err != nil {
		return errors.New("placeholder flags unreadable")
	}
	if err := unix.IoctlSetPointerInt(int(d.Fd()), unix.FS_IOC_SETFLAGS, flags|fsImmutable); err != nil {
		return errors.New("placeholder could not be protected")
	}
	return nil
}

func openSlotDir(path string) (*os.File, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), path), nil
}
