//go:build !linux || !amd64

package restoreview

import "syscall"

func Attributes() (*syscall.SysProcAttr, error) { return nil, ErrView }
func Enter(Files) (Files, error)                { return Files{}, ErrView }
