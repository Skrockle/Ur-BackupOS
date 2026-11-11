//go:build !linux

package restic

import "errors"

// platformFreeSpace is unavailable on non-Linux controller platforms; the
// native engine and the data block garbage collection are Linux-only.
func platformFreeSpace(path string) (uint64, error) {
	return 0, errors.New("free space unavailable")
}
