// Package sourceguard adds a kernel file-opening boundary in a dedicated native
// launcher. It is not source admission, a snapshot helper, or process isolation.
package sourceguard

import (
	"errors"
	"os"
)

var ErrBoundary = errors.New("qualified source process boundary unavailable")

// Files contains held, trusted descriptors, never paths from network requests.
// Binary must already be verified by the shared nativeexec binary-pin owner.
// The caller must whitelist all inherited descriptors independently.
type Files struct {
	Source, Repository, Runtime, Binary *os.File
}
