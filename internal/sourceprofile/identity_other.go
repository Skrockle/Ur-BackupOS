//go:build !linux && !darwin

package sourceprofile

import "os"

func directoryIdentity(os.FileInfo) (string, error) { return "", ErrProfile }
