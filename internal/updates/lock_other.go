//go:build !linux && !darwin

package updates

import (
	"errors"
	"os"
)

func lockInstallation(*os.Root) (*os.File, error) {
	return nil, errors.New("native activation is only qualified for Linux and macOS")
}
