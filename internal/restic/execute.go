package restic

import (
	"context"
	"os"
	"os/exec"
	"ur-backupos/internal/nativeexec"
)

func platformSupported() bool { return nativeexec.Supported() }
func platformCommand(ctx context.Context, binary, password, guard *os.File, dir string, args []string) (*exec.Cmd, error) {
	return nativeexec.Command(ctx, binary, []*os.File{password, guard}, dir, args)
}
func platformQuiet(pid int) bool { return nativeexec.GroupQuiet(pid) }
func exitCode(err error) int     { return nativeexec.ExitCode(err) }
