//go:build linux || darwin

package privatefs

import (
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
