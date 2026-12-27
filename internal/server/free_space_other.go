//go:build !linux

package server

import "errors"

func freeSpace(string) (uint64, error) { return 0, errors.New("free space unavailable") }

func mountUse(string) (slotUse, error) {
	return slotUse{}, errors.New("file system size unavailable")
}
