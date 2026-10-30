package sourceexec

import (
	"bytes"
	"context"
	"sync"
	"testing"
	"time"
	"ur-backupos/internal/agentwire"
)

type recordedControl struct {
	mu     sync.Mutex
	buffer bytes.Buffer
	closed bool
}

func (w *recordedControl) Write(data []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return 0, ErrPlan
	}
	return w.buffer.Write(data)
}
func (w *recordedControl) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.closed = true
	return nil
}
func TestFeedMustConfirmObservationBeforeEmittingStartPlan(t *testing.T) {
	writer := &recordedControl{}
	if e := Feed(context.Background(), writer, testPlan(t), func() (agentwire.Offer, error) { return agentwire.Offer{}, ErrPlan }); e == nil {
		t.Fatal("missing observation accepted")
	}
	writer.mu.Lock()
	defer writer.mu.Unlock()
	if writer.buffer.Len() != 0 {
		t.Fatal("start plan emitted before fresh observation was confirmed")
	}
	if !writer.closed {
		t.Fatal("failed observation retained control pipe")
	}
}

func TestFeedRejectsExpiredStartWindowWithoutPlanBytes(t *testing.T) {
	p := testPlan(t)
	p.StartBefore = time.Now().Add(-time.Second)
	p.Offer.StartBefore = p.StartBefore
	writer := &recordedControl{}
	if err := Feed(context.Background(), writer, p, func() (agentwire.Offer, error) { return p.Offer, nil }); err == nil {
		t.Fatal("expired launch plan emitted")
	}
	if writer.buffer.Len() != 0 || !writer.closed {
		t.Fatal("expired start emitted bytes or retained pipe")
	}
}
