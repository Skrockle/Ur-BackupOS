// Package load contains trusted host observations, never browser/agent claims.
package load

import (
	"math"
	"time"
)

type Sample struct {
	At                                             time.Time
	CPU, Memory, IOPressure, NetworkBytesPerSecond float64
	Valid                                          bool
}
type Limits struct {
	CPU, Memory, IOPressure int
	NetworkMbps             int
}

func (l Limits) Valid() bool {
	return l.CPU >= 1 && l.CPU <= 95 && l.Memory >= 1 && l.Memory <= 95 && l.IOPressure >= 1 && l.IOPressure <= 50 && l.NetworkMbps >= 1 && l.NetworkMbps <= 1000000
}
func (s Sample) Allows(now time.Time, l Limits) bool {
	age := now.UTC().Sub(s.At.UTC())
	if !s.Valid || !l.Valid() || s.At.IsZero() || s.At.After(now) || age < 0 || age > 5*time.Second || now.Sub(s.At) > 5*time.Second {
		return false
	}
	for _, v := range []float64{s.CPU, s.Memory, s.IOPressure, s.NetworkBytesPerSecond} {
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
			return false
		}
	}
	return s.CPU < float64(l.CPU) && s.Memory < float64(l.Memory) && s.IOPressure < float64(l.IOPressure) && s.NetworkBytesPerSecond < float64(l.NetworkMbps)*125000
}
