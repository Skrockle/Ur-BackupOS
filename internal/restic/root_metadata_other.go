//go:build !linux || !amd64

package restic

import "os"

func applyRootMetadata(*os.File, rootMetadata) error { return ErrUnavailable }
