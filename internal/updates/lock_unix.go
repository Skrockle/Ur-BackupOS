//go:build linux || darwin

package updates

import (
	"errors"
	"golang.org/x/sys/unix"
	"os"
)

func lockInstallation(root *os.Root) (*os.File, error) {
	f, err := root.OpenFile("update.lock", os.O_RDWR|os.O_CREATE|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0600)
	if err != nil {
		return nil, errors.New("open update lock")
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		f.Close()
		return nil, errors.New("invalid update lock")
	}
	if err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		f.Close()
		return nil, errors.New("another update holds the installation lock")
	}
	return f, nil
}
