//go:build !linux

package storageprov

import (
	"context"
	"errors"
)

// HostSlots exists only on Linux.
type HostSlots struct{}

func (HostSlots) Facts(string) (SlotFacts, error) {
	return SlotFacts{}, errors.New("not supported on this platform")
}

func (HostSlots) Placeholder(context.Context, Runner, string) error {
	return errors.New("not supported on this platform")
}
