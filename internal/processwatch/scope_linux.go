//go:build linux

package processwatch

import (
	"os/exec"
	"ur-backupos/internal/nativeexec"
)

func qualifiedGroup(command *exec.Cmd) bool {
	return nativeexec.Supported() && command != nil && command.Process == nil && command.ProcessState == nil && command.SysProcAttr != nil && command.SysProcAttr.Setpgid && command.SysProcAttr.Pgid == 0 && command.Cancel != nil
}
