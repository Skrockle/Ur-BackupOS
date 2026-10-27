//go:build linux || darwin

package state

import (
	"errors"
	"os"
	"ur-backupos/internal/privatefs"

	"golang.org/x/sys/unix"
)

func nativeSupported() bool { return privatefs.Supported() }
func trustedDirectory(info os.FileInfo) bool {
	return privatefs.TrustedDirectory(info)
}
func privateOwned(info os.FileInfo) bool {
	return privatefs.PrivateOwned(info)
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
