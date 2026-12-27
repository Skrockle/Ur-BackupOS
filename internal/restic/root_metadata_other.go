//go:build !linux || !amd64

package restic

import "os"

func applyOwnedRootMetadata(*os.File, rootMetadata, bool) error { return ErrUnavailable }
