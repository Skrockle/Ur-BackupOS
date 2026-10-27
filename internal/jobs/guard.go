package jobs

import (
	"context"
	"errors"
	"sync"
	"time"
)

// Guard is a local-helper building block, NOT a substitute for an independent
// helper process. Hold must live beside the consistency operation on the source
// and be installed before freezing; release must atomically invalidate the
// source's session (preventing a late freeze), thaw idempotently, and honor its
// context. That protocol is a future helper obligation, not implemented here.
type Guard struct {
	stop chan struct{}
	done chan struct{}
	once sync.Once
	err  error
}

func Hold(ctx context.Context, limit time.Duration, release func(context.Context) error) (*Guard, error) {
	if limit <= 0 || limit > 30*time.Second || release == nil {
		return nil, errors.New("invalid local release guard")
	}
	g := &Guard{stop: make(chan struct{}), done: make(chan struct{})}
	go func() {
		defer close(g.done)
		timer := time.NewTimer(limit)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
		case <-g.stop:
		}
		// Controller cancellation must never cancel the local release action.
		cleanup, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		err := release(cleanup)
		if err != nil || cleanup.Err() != nil {
			g.err = errors.New("local release unconfirmed")
		}
	}()
	return g, nil
}
func (g *Guard) Done() <-chan struct{} { return g.done }
func (g *Guard) Close(ctx context.Context) error {
	g.once.Do(func() { close(g.stop) })
	select {
	case <-g.done:
		return g.err
	case <-ctx.Done():
		return errors.New("local release wait expired; state unknown")
	}
}
