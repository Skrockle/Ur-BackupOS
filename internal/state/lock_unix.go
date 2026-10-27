//go:build linux || darwin

package state

import (
	"os"
	"ur-backupos/internal/privatefs"
)

func nativeSupported() bool { return privatefs.Supported() }
func trustedDirectory(info os.FileInfo) bool {
	return privatefs.TrustedDirectory(info)
}
func privateOwned(info os.FileInfo) bool {
	return privatefs.PrivateOwned(info)
}
func lockState(root *os.Root) (*os.File, error) { return privatefs.Lock(root, "state.lock") }
