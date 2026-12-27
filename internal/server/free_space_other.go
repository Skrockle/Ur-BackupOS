//go:build !linux

package server

import "errors"

func freeSpace(string) (uint64, error) { return 0, errors.New("free space unavailable") }

func mountUse(string) (used, size uint64, err error) {
	return 0, 0, errors.New("file system size unavailable")
}
