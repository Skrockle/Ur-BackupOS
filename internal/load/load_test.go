package load

import (
	"math"
	"testing"
	"time"
)

func TestHeadroomRequiresFreshCompleteFiniteObservation(t *testing.T) {
	now := time.Now()
	l := Limits{75, 85, 10, 800}
	base := Sample{now, 20, 40, 1, 1000, true}
	if !base.Allows(now, l) {
		t.Fatal("fresh sample blocked")
	}
	for _, edit := range []func(*Sample){func(s *Sample) { s.Valid = false }, func(s *Sample) { s.At = now.Add(-6 * time.Second) }, func(s *Sample) { s.At = now.Add(time.Second) }, func(s *Sample) { s.CPU = 75 }, func(s *Sample) { s.Memory = 85 }, func(s *Sample) { s.IOPressure = 10 }, func(s *Sample) { s.NetworkBytesPerSecond = 100000000 }, func(s *Sample) { s.CPU = math.NaN() }, func(s *Sample) { s.Memory = math.Inf(1) }, func(s *Sample) { s.IOPressure = -1 }} {
		s := base
		edit(&s)
		if s.Allows(now, l) {
			t.Fatal("unsafe observation allowed", s)
		}
	}
}
