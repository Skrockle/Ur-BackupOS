package agentclient

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"time"
	"ur-backupos/internal/agentwire"
)

var ErrWatch = errors.New("agent execution observation stopped; reconcile operation")

// Watch observes an existing dispatch. Its context is an additional stop gate,
// never permission to start a source helper or release a repository secret.
// Cancellation does not prove native process exit or backend completion.
type Watch struct {
	ctx    context.Context
	cancel context.CancelCauseFunc
	done   chan struct{}
	offer  agentwire.Offer
	lease  atomic.Int64
}

func (w *Watch) Context() context.Context { return w.ctx }

// CurrentOffer copies only the most recently confirmed metadata binding. It is
// not source/secret permission and cannot revive a stopped observation.
func (w *Watch) CurrentOffer() (agentwire.Offer, error) {
	if w.ctx.Err() != nil {
		return agentwire.Offer{}, ErrWatch
	}
	current := w.offer
	current.LeaseUntil = time.Unix(0, w.lease.Load()).UTC()
	if !time.Now().Before(current.LeaseUntil) {
		return agentwire.Offer{}, ErrWatch
	}
	return current, nil
}
func (w *Watch) Close() {
	w.cancel(ErrWatch)
	<-w.done
}

// Watch performs fresh mTLS observation before returning. It never renews a
// controller claim. At most eight monitors share this client's bounded transport.
func (c *Client) Watch(ctx context.Context, offer agentwire.Offer, maximum time.Duration) (*Watch, error) {
	encoded, e := json.Marshal([]agentwire.Offer{offer})
	if e != nil {
		return nil, ErrWatch
	}
	if _, e = agentwire.DecodeOffers(encoded, c.binding, time.Now().UTC()); e != nil {
		return nil, ErrWatch
	}
	if c.watches.Add(1) > 8 {
		c.watches.Add(-1)
		return nil, ErrWatch
	}
	return startWatch(ctx, c.lifetime, offer, maximum, time.Second, c.Poll, func() { c.watches.Add(-1) })
}

func startWatch(parent, lifetime context.Context, offer agentwire.Offer, maximum, interval time.Duration, poll func(context.Context) ([]agentwire.Offer, error), release func()) (*Watch, error) {
	if maximum < time.Millisecond || maximum > 7*24*time.Hour || interval <= 0 || poll == nil || !time.Now().Before(offer.LeaseUntil) {
		release()
		return nil, ErrWatch
	}
	ctx, cancel := context.WithCancelCause(parent)
	w := &Watch{ctx: ctx, cancel: cancel, done: make(chan struct{}), offer: offer}
	stopLifetime := context.AfterFunc(lifetime, func() { cancel(ErrWatch) })
	maximumTimer := time.AfterFunc(maximum, func() { cancel(ErrWatch) })
	// Convert the wire wall-clock deadline once to a local monotonic deadline.
	// Repeated identical offers must not extend it after a wall-clock change.
	leaseDeadline := time.Now().Add(time.Until(offer.LeaseUntil))
	leaseTimer := time.AfterFunc(time.Until(leaseDeadline), func() { cancel(ErrWatch) })
	cleanup := func() {
		cancel(ErrWatch)
		stopLifetime()
		maximumTimer.Stop()
		leaseTimer.Stop()
		release()
		close(w.done)
	}
	lastLease := offer.LeaseUntil
	observe := func() bool {
		offers, e := poll(ctx)
		if e != nil || ctx.Err() != nil || !time.Now().Before(leaseDeadline) {
			return false
		}
		for _, current := range offers {
			if agentwire.SameExecution(current, offer) {
				if current.LeaseUntil.Before(lastLease) || !time.Now().Before(current.LeaseUntil) {
					return false
				}
				if current.LeaseUntil.After(lastLease) {
					leaseDeadline = leaseDeadline.Add(current.LeaseUntil.Sub(lastLease))
					lastLease = current.LeaseUntil
					leaseTimer.Reset(time.Until(leaseDeadline))
				}
				w.lease.Store(current.LeaseUntil.UnixNano())
				return ctx.Err() == nil
			}
		}
		return false
	}
	if !observe() {
		cleanup()
		return nil, ErrWatch
	}
	go func() {
		defer cleanup()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if !observe() {
					return
				}
			}
		}
	}()
	return w, nil
}
