//go:build linux

package server

import (
	"fmt"

	"golang.org/x/sys/unix"
)

func freeSpace(path string) (uint64, error) {
	var stat unix.Statfs_t
	if err := unix.Statfs(path, &stat); err != nil {
		return 0, err
	}
	return stat.Bavail * uint64(stat.Bsize), nil
}

// mountUse is the used part, the size and the device of a file system.
func mountUse(path string) (slotUse, error) {
	var stat unix.Statfs_t
	if err := unix.Statfs(path, &stat); err != nil {
		return slotUse{}, err
	}
	var info unix.Stat_t
	if err := unix.Stat(path, &info); err != nil {
		return slotUse{}, err
	}
	block := uint64(stat.Bsize)
	return slotUse{(stat.Blocks - min(stat.Bavail, stat.Blocks)) * block, stat.Blocks * block, fmt.Sprintf("%d:%d", unix.Major(info.Dev), unix.Minor(info.Dev))}, nil
}
