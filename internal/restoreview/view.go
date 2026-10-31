// Package restoreview builds the private filesystem view of a dedicated local
// restore launcher. It supplies no job, secret, point or destination authority.
package restoreview

import (
	"errors"
	"ur-backupos/internal/sourceguard"
)

var ErrView = errors.New("qualified restore filesystem view unavailable")

// Files are held private capabilities already admitted by the common owners.
// Enter closes these originals on success and returns new namespace-view FDs.
type Files = sourceguard.RestoreFiles
