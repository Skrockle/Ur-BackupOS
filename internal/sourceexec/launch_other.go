//go:build !linux || !amd64

package sourceexec

import (
	"context"
	"os"
	"os/exec"
)

func Command(context.Context, *os.File, *os.File, *os.File, *os.File, *os.File, *os.File, *os.File, *os.File, string) (*exec.Cmd, error) {
	return nil, ErrPlan
}
func Run(context.Context) int { return 126 }
func Worker() int             { return 126 }

func CommandOwned(context.Context, *os.File, *os.File, *os.File, *os.File, *os.File, *os.File, *os.File, *os.File, *os.File, string) (*exec.Cmd, error) {
	return nil, ErrPlan
}
func RunOwned(context.Context) int { return 126 }

func RestoreRunOwned(context.Context) int { return 126 }
func RestoreWorker() int                  { return 126 }
func CommandRestoreOwned(context.Context, *os.File, *os.File, *os.File, *os.File, *os.File, *os.File, *os.File, *os.File, *os.File, string) (*exec.Cmd, error) {
	return nil, ErrPlan
}

func CommandManifest(context.Context, *os.File, *os.File, *os.File, *os.File, *os.File, *os.File, *os.File, *os.File, string) (*exec.Cmd, error) {
	return nil, ErrPlan
}
func RunManifest(context.Context) int { return 126 }
func ManifestWorker() int             { return 126 }
