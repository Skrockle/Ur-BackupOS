//go:build !linux

package processwatch

import "os/exec"

func qualifiedGroup(*exec.Cmd) bool { return false }
