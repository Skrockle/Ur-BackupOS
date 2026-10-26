//go:build linux || darwin

package state

import (
	"errors"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

func nativeSupported() bool { return true }
func trustedDirectory(info os.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && info.IsDir() && (st.Uid == 0 || st.Uid == uint32(os.Geteuid())) && (info.Mode().Perm()&0022 == 0 || info.Mode()&os.ModeSticky != 0)
}
func privateOwned(info os.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && st.Uid == uint32(os.Geteuid()) && info.Mode().Perm()&0077 == 0 && (!info.Mode().IsRegular() || st.Nlink == 1)
}
func lockState(root *os.Root) (*os.File, error) {
	f, err := root.OpenFile("state.lock", os.O_CREATE|os.O_RDWR|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0600)
	if err != nil {
		return nil, errors.New("open state lock")
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || !privateOwned(info) {
		f.Close()
		return nil, errors.New("invalid state lock")
	}
	if err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		f.Close()
		return nil, errors.New("another controller owns state")
	}
	return f, nil
}
