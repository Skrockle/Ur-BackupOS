//go:build !linux && !darwin

package updates

import "os"

func openLocal(path string) (*os.File, error) { return os.Open(path) }
