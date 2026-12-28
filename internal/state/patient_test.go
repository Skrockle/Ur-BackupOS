package state

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"ur-backupos/internal/testsupport"
)

// A busy state must not end the startup check before its own time is over.
func TestPatientAccessWaitsForItsOwnDeadline(t *testing.T) {
	s, err := Initialize(context.Background(), filepath.Join(testsupport.TempDir(t), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	s.gate <- struct{}{}
	free := time.AfterFunc(transactionTime+time.Second, s.release)
	defer free.Stop()
	short := make(chan error, 1)
	go func() { _, err := s.Inventory(ctx); short <- err }()
	if _, err := s.Inventory(Patient(ctx)); err != nil {
		t.Fatal("startup check gave up early:", err)
	}
	if err := <-short; !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("ordinary access lost its limit:", err)
	}
	if TransactionTime(Patient(context.Background())) != transactionTime {
		t.Fatal("access without any limit")
	}
	over, cancel := context.WithTimeout(context.Background(), time.Nanosecond)
	defer cancel()
	if _, err := s.Inventory(Patient(over)); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("own deadline ignored:", err)
	}
}
