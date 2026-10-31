//go:build linux || darwin

package sourceprofile

import (
	"os"
	"ur-backupos/internal/privatefs"
)

// directoryIdentity detects a changed native directory across process restarts.
// Device/inode identity is not a substitute for qualified filesystem UUID,
// mount or snapshot identity; ambiguity must remain blocked by later admission.
func directoryIdentity(info os.FileInfo) (string, error) {
	identity, err := privatefs.DirectoryIdentity(info)
	if err != nil {
		return "", ErrProfile
	}
	return identity, nil
}
