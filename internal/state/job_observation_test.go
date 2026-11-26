package state

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestJobObservationSkipsOwnedStoreInsteadOfQueueing(t *testing.T) {
	if !nativeSupported() {
		t.Skip("native state unavailable")
	}
	ctx := context.Background()
	s, e := Initialize(ctx, filepath.Join(t.TempDir(), "state"))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	if e = s.acquire(ctx); e != nil {
		t.Fatal(e)
	}
	done := make(chan error, 1)
	go func() { _, e := s.ObserveJobStates(ctx); done <- e }()
	select {
	case e = <-done:
		s.release()
		if e == nil {
			t.Fatal("read during occupied store gate")
		}
	case <-time.After(time.Second):
		s.release()
		t.Fatal("observation waited on the owned state")
	}
	counts, e := s.ObserveJobStates(ctx)
	if e != nil || counts != (JobStateCounts{}) {
		t.Fatal("available empty state not observed", e)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, e = s.ObserveJobStates(canceled); e == nil {
		t.Fatal("canceled observation reported fresh data")
	}
}
