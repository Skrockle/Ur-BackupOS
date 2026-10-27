//go:build linux || darwin

package privatefs

import (
	"errors"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

func Supported() bool { return true }

func TrustedDirectory(info os.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && info.IsDir() && (st.Uid == 0 || st.Uid == uint32(os.Geteuid())) && (info.Mode().Perm()&0022 == 0 || info.Mode()&os.ModeSticky != 0)
}

func PrivateOwned(info os.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && st.Uid == uint32(os.Geteuid()) && info.Mode().Perm()&0077 == 0 && (!info.Mode().IsRegular() || st.Nlink == 1)
}

func openFile(root *os.Root, name string, flags int) (*os.File, error) {
	return root.OpenFile(name, flags|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0600)
}

func Lock(root *os.Root, name string) (*os.File, error) {
	f, err := openFile(root, name, os.O_CREATE|os.O_RDWR)
	if err != nil {
		return nil, errors.New("private lock unavailable")
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || !PrivateOwned(info) {
		f.Close()
		return nil, errors.New("private lock rejected")
	}
	if err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		f.Close()
		return nil, errors.New("private directory already owned")
	}
	return f, nil
}
