//go:build !linux || !amd64

package agentrun

import (
	"context"
	"os"

	"ur-backupos/internal/agentwire"
	"ur-backupos/internal/sourceexec"
)

// Prepare refuses the pinned local start outside the qualified Linux/amd64
// profile. There is no fallback launcher and no platform-conditional
// permission relaxation.
func (l NativeLauncher) Prepare(agentwire.Binding) (sourceexec.Plan, error) {
	return sourceexec.Plan{}, ErrRefused
}

// Start refuses the pinned local start outside the qualified Linux/amd64
// profile. It closes both readers: no descriptor outlives the refusal.
func (l NativeLauncher) Start(_ context.Context, _ sourceexec.Plan, password, control *os.File) (Execution, error) {
	password.Close()
	control.Close()
	return nil, ErrRefused
}

// StartManifest refuses like Start outside the qualified profile.
func (l NativeLauncher) StartManifest(ctx context.Context, plan sourceexec.Plan, password, control *os.File) (Execution, error) {
	return l.Start(ctx, plan, password, control)
}
