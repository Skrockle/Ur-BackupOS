//go:build unix

package slotswitch

import (
	"os"
	"path/filepath"
	"syscall"
)

// lock serialises Begin and Resume across goroutines and processes.
func (m *Machine) lock() (func(), error) {
	f, err := os.OpenFile(filepath.Join(m.dir, "lock"), os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, ErrBusy
	}
	return func() { f.Close() }, nil
}
