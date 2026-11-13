//go:build !linux

package restorebinding

import "errors"

// platformFreeSpace is unavailable on non-Linux controller platforms; the
// native restore engine is Linux-only.
func platformFreeSpace(path string) (uint64, error) {
	return 0, errors.New("free space unavailable")
}
