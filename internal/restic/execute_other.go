//go:build !linux

package restic

import (
	"context"
	"os"
	"os/exec"
)

func platformSupported() bool { return false }
func platformCommand(context.Context, *os.File, *os.File, *os.File, string, []string) (*exec.Cmd, error) {
	return nil, ErrUnavailable
}
func platformQuiet(int) bool { return false }
func exitCode(error) int     { return -1 }
