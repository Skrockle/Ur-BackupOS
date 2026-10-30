//go:build !linux || !amd64

package sourceguard

func ABI() (int, error)       { return 0, ErrBoundary }
func SealForExec(Files) error { return ErrBoundary }
