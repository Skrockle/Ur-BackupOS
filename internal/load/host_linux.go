//go:build linux

package load

import (
	"context"
	"time"
)

func NewHostSource() Source { return &hostSampler{read: boundedKernelRead, now: time.Now} }

// HostCountersAvailable probes readability and shape, not live headroom or qualification.
func HostCountersAvailable(ctx context.Context) bool {
	if ctx.Err() != nil {
		return false
	}
	h := &hostSampler{read: boundedKernelRead}
	_, err := h.counters(time.Now())
	return err == nil && ctx.Err() == nil
}
