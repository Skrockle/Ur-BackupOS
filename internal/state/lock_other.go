//go:build !linux && !darwin

package state

import (
	"errors"
	"os"
)

func nativeSupported() bool             { return false }
func trustedDirectory(os.FileInfo) bool { return false }
func privateOwned(os.FileInfo) bool     { return false }
func lockState(*os.Root) (*os.File, error) {
	return nil, errors.New("native state permissions and locks unqualified")
}
