//go:build !linux || !amd64

package sourceguard

func ABI() (int, error)                       { return 0, ErrBoundary }
func SealForExec(Files) error                 { return ErrBoundary }
func SealRestoreForExec(RestoreFiles) error   { return ErrBoundary }
func ValidateRestoreFiles(RestoreFiles) error { return ErrBoundary }
func DenyOwnerChange() error                  { return ErrBoundary }
