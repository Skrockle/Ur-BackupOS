//go:build !linux

package load

import (
	"context"
	"errors"
)

type unavailableHost struct{}

func (unavailableHost) Sample(context.Context) (Sample, error) {
	return Sample{}, errors.New("native host load source not qualified on this platform")
}
func NewHostSource() Source { return unavailableHost{} }

func HostCountersAvailable(context.Context) bool { return false }
