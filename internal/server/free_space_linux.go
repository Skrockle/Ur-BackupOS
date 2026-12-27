//go:build linux

package server

import "golang.org/x/sys/unix"

func freeSpace(path string) (uint64, error) {
	var stat unix.Statfs_t
	if err := unix.Statfs(path, &stat); err != nil {
		return 0, err
	}
	return stat.Bavail * uint64(stat.Bsize), nil
}

// mountUse is the used part and the size of a file system.
func mountUse(path string) (used, size uint64, err error) {
	var stat unix.Statfs_t
	if err := unix.Statfs(path, &stat); err != nil {
		return 0, 0, err
	}
	return (stat.Blocks - min(stat.Bavail, stat.Blocks)) * uint64(stat.Bsize), stat.Blocks * uint64(stat.Bsize), nil
}
