//go:build linux && amd64

package sourceexec

import (
	"testing"
	"time"
)

func TestPrivateWorkerCutoffCannotResetAcrossStages(t *testing.T) {
	p := testPlan(t)
	p.StartBefore = time.Now().Add(time.Hour)
	tick, err := captureStartTick(time.Now().Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if !startTickPermitted(p, tick) {
		t.Fatal("valid shared cutoff rejected")
	}
	// The transferred kernel tick stays authoritative even if the wall deadline
	// would allow another hour. No host clock changes are made for this test.
	now, err := monotonicTick()
	if err != nil {
		t.Fatal(err)
	}
	for _, expired := range []int64{0, -1, now - 1} {
		if startTickPermitted(p, expired) {
			t.Fatal("expired shared cutoff extended by wall deadline")
		}
	}
	if _, err = captureStartTick(time.Now().Add(-time.Second)); err == nil {
		t.Fatal("expired capture")
	}
	p.StartBefore = time.Time{}
	if !startTickPermitted(p, 0) || startTickPermitted(p, tick) {
		t.Fatal("unbounded plan accepts incompatible worker cutoff")
	}
}
