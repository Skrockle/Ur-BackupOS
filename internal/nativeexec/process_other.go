//go:build !linux

package nativeexec

import (
	"context"
	"os"
	"os/exec"
)

func readOnlyBinary(*os.File) bool { return false }

func Supported() bool { return false }
func Command(context.Context, *os.File, []*os.File, string, []string) (*exec.Cmd, error) {
	return nil, ErrUnavailable
}
func GroupQuiet(int) bool { return false }
func ExitCode(error) int  { return -1 }
