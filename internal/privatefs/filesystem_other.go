//go:build !linux

package privatefs

import "os"

// No qualified identifier: DirectoryIdentity alone decides, as before.
func filesystemIdentifier(*os.File) (kind, id string, inode uint64, err error) {
	return "", "", 0, nil
}
