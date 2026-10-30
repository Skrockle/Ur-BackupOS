//go:build linux

package nativeexec

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"time"
)

func Supported() bool { return runtime.GOARCH == "amd64" }

func readOnlyBinary(file *os.File) bool {
	flags, _, errno := syscall.Syscall(syscall.SYS_FCNTL, file.Fd(), syscall.F_GETFL, 0)
	return errno == 0 && flags&syscall.O_ACCMODE == syscall.O_RDONLY
}

// Command assigns binary FD3; subsequent extra descriptors start at FD4.
// The caller retains ownership until Wait and independent quiescence.
func Command(ctx context.Context, binary *os.File, extra []*os.File, dir string, args []string) (*exec.Cmd, error) {
	if binary == nil || len(extra) < 1 || len(extra) > 8 {
		return nil, ErrUnavailable
	}
	for _, file := range extra {
		if file == nil {
			return nil, ErrUnavailable
		}
	}
	cmd := exec.CommandContext(ctx, "/proc/self/fd/3", args...)
	cmd.ExtraFiles = append([]*os.File{binary}, extra...)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + dir, "TMPDIR=" + filepath.Join(dir, "tmp"), "GOMAXPROCS=2"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		e := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if e == syscall.ESRCH {
			return os.ErrProcessDone
		}
		return e
	}
	cmd.WaitDelay = 3 * time.Second
	return cmd, nil
}
func GroupQuiet(pid int) bool { return pid > 0 && syscall.Kill(-pid, 0) == syscall.ESRCH }
func ExitCode(err error) int {
	if err == nil {
		return 0
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode()
	}
	return -1
}
