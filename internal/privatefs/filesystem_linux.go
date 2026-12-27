package privatefs

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"os"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// xfsGeometry is XFS_IOC_FSGEOMETRY_V1, _IOR('X', 100, struct xfs_fsop_geom_v1).
// The 112 bytes hold the file system UUID at offset 64.
const xfsGeometry = 2<<30 | 112<<16 | 'X'<<8 | 100

// filesystemIdentifier names the file system and the inode of an open
// directory without privileges. One fixed method per file system, because
// another one would give another value for the same directory:
//
//   - XFS: the UUID from its geometry. Its f_fsid is only the device number.
//   - ext4: f_fsid, which the kernel folds from the UUID.
//   - btrfs: f_fsid, folded from the UUID and the subvolume. The subvolume is
//     needed: a snapshot has the same UUID and the same inode numbers.
//
// Every other file system has no identifier here.
func filesystemIdentifier(f *os.File) (kind, id string, inode uint64, err error) {
	info, err := f.Stat()
	if err != nil {
		return "", "", 0, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return "", "", 0, errors.New("native directory identity unavailable")
	}
	connection, err := f.SyscallConn()
	if err != nil {
		return "", "", 0, err
	}
	var call error
	if err = connection.Control(func(fd uintptr) { kind, id, call = filesystemOf(fd) }); err != nil {
		return "", "", 0, err
	}
	return kind, id, stat.Ino, call
}

func filesystemOf(fd uintptr) (kind, id string, err error) {
	var fs unix.Statfs_t
	if err = unix.Fstatfs(int(fd), &fs); err != nil {
		return "", "", err
	}
	var value []byte
	switch int64(fs.Type) {
	case unix.XFS_SUPER_MAGIC:
		var geometry [112]byte
		if _, _, code := unix.Syscall(unix.SYS_IOCTL, fd, xfsGeometry, uintptr(unsafe.Pointer(&geometry))); code != 0 {
			return "", "", code
		}
		kind, value = "xfs", geometry[64:80]
	case unix.EXT4_SUPER_MAGIC:
		kind, value = "ext4", fsid(fs)
	case unix.BTRFS_SUPER_MAGIC:
		kind, value = "btrfs", fsid(fs)
	default:
		return "", "", nil
	}
	for _, b := range value {
		if b != 0 {
			return kind, hex.EncodeToString(value), nil
		}
	}
	return "", "", nil
}

func fsid(fs unix.Statfs_t) []byte {
	value := binary.BigEndian.AppendUint32(nil, uint32(fs.Fsid.Val[0]))
	return binary.BigEndian.AppendUint32(value, uint32(fs.Fsid.Val[1]))
}
