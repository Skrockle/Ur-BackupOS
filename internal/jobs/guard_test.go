package jobs

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestLocalReleaseOnDeadlineCancellationAndNormalEnd(t *testing.T) {
	for _, reason := range []string{"deadline", "cancellation", "normal"} {
		t.Run(reason, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var calls atomic.Int32
			g, err := Hold(ctx, 15*time.Millisecond, func(ctx context.Context) error {
				if ctx.Err() != nil {
					t.Error("controller cancellation prevented local cleanup")
				}
				calls.Add(1)
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if reason == "cancellation" {
				cancel()
			}
			wait, cancelWait := context.WithTimeout(context.Background(), time.Second)
			defer cancelWait()
			if reason == "normal" {
				if err = g.Close(wait); err != nil {
					t.Fatal(err)
				}
			} else {
				select {
				case <-g.Done():
				case <-wait.Done():
					t.Fatal("missing local release")
				}
			}
			if err = g.Close(wait); err != nil {
				t.Fatal(err)
			}
			if calls.Load() != 1 {
				t.Fatal("release was not exactly once")
			}
		})
	}
	if _, err := Hold(context.Background(), 31*time.Second, func(context.Context) error { return nil }); err == nil {
		t.Fatal("unbounded freeze accepted")
	}
}

func TestStuckLocalReleaseIsNeverReportedAsThawed(t *testing.T) {
	exit := make(chan struct{})
	defer close(exit)
	g, err := Hold(context.Background(), time.Millisecond, func(context.Context) error { <-exit; return nil })
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if err = g.Close(ctx); err == nil {
		t.Fatal("stuck release reported as complete")
	}
}

func TestFailedLocalReleaseRemainsVisible(t *testing.T) {
	g, err := Hold(context.Background(), time.Millisecond, func(context.Context) error { return errors.New("synthetic release failure") })
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err = g.Close(ctx); err == nil {
		t.Fatal("failed local release hidden")
	}
}
