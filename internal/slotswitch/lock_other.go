//go:build !unix

package slotswitch

import "errors"

func (m *Machine) lock() (func(), error) {
	return nil, errors.New("slotswitch: unsupported platform")
}
