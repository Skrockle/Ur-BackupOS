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

// RestoreFiles separates a read-only repository from the writable restore
// target. RepositoryLocks must be precisely the held repository's locks child.
// It permits restic's normal reader lock without granting writes to backup data.
// All inherited descriptors still require an independent launcher whitelist.
type RestoreFiles struct {
	Repository, RepositoryLocks, Target, Runtime, Binary *os.File
}
