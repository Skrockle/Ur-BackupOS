//go:build linux

package restorebinding

import (
	"golang.org/x/sys/unix"
)

// platformFreeSpace returns the available bytes on the filesystem holding the
// destination root, so a restore can refuse a critically full target before
// any native work starts.
func platformFreeSpace(path string) (uint64, error) {
	var stat unix.Statfs_t
	if err := unix.Statfs(path, &stat); err != nil {
		return 0, err
	}
	return stat.Bavail * uint64(stat.Bsize), nil
}
