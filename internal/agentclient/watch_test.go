package agentclient

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"ur-backupos/internal/agentwire"
)

func watchOffer() agentwire.Offer {
	return agentwire.Offer{ProtocolVersion: agentwire.OfferVersion, JobID: "job", ExecutionID: strings.Repeat("a", 32), PolicyID: "daily", SourceID: "source", RepositoryID: "repo", Operation: "backup", LeaseUntil: time.Now().Add(time.Second)}
}

func TestWatchLeaseTimerInterruptsBlockedPoll(t *testing.T) {
	offer := watchOffer()
	offer.LeaseUntil = time.Now().Add(150 * time.Millisecond)
	var calls atomic.Int32
	watch, e := startWatch(context.Background(), context.Background(), offer, time.Second, 10*time.Millisecond, func(ctx context.Context) ([]agentwire.Offer, error) {
		if calls.Add(1) == 1 {
			return []agentwire.Offer{offer}, nil
		}
		<-ctx.Done()
		return nil, ctx.Err()
	}, func() {})
	if e != nil {
		t.Fatal(e)
	}
	defer watch.Close()
	select {
	case <-watch.Context().Done():
	case <-time.After(time.Second):
		t.Fatal("blocked RPC defeated lease timer")
	}
	if !errors.Is(context.Cause(watch.Context()), ErrWatch) {
		t.Fatal("lease stop cause lost")
	}
}

func TestWatchNeverRevivesOrExtendsLocalMaximum(t *testing.T) {
	for _, failure := range []string{"missing", "replacement", "regression", "transport", "maximum", "start-window"} {
		t.Run(failure, func(t *testing.T) {
			offer := watchOffer()
			var calls atomic.Int32
			watch, e := startWatch(context.Background(), context.Background(), offer, 150*time.Millisecond, 10*time.Millisecond, func(context.Context) ([]agentwire.Offer, error) {
				current := offer
				if calls.Add(1) > 1 {
					switch failure {
					case "missing":
						return nil, nil
					case "start-window":
						current.StartBefore = time.Now().Add(time.Minute)
					case "replacement":
						current.ExecutionID = strings.Repeat("b", 32)
					case "regression":
						current.LeaseUntil = offer.LeaseUntil.Add(-time.Millisecond)
					case "transport":
						return nil, ErrTransport
					case "maximum":
						current.LeaseUntil = time.Now().Add(time.Second)
					}
				}
				return []agentwire.Offer{current}, nil
			}, func() {})
			if e != nil {
				t.Fatal(e)
			}
			defer watch.Close()
			select {
			case <-watch.Context().Done():
			case <-time.After(time.Second):
				t.Fatal("watchdog did not stop", failure)
			}
			watch.Close()
			before := calls.Load()
			time.Sleep(20 * time.Millisecond)
			if calls.Load() != before {
				t.Fatal("stopped monitor resumed polling")
			}
		})
	}
}

func TestWatchAcceptsFreshLeaseButRejectsInitialMismatch(t *testing.T) {
	offer := watchOffer()
	offer.LeaseUntil = time.Now().Add(100 * time.Millisecond)
	var calls atomic.Int32
	watch, e := startWatch(context.Background(), context.Background(), offer, time.Second, 10*time.Millisecond, func(context.Context) ([]agentwire.Offer, error) {
		current := offer
		if calls.Add(1) > 1 {
			current.LeaseUntil = offer.LeaseUntil.Add(time.Second)
		}
		return []agentwire.Offer{current}, nil
	}, func() {})
	if e != nil {
		t.Fatal(e)
	}
	defer watch.Close()
	select {
	case <-watch.Context().Done():
		t.Fatal("confirmed lease extension ignored")
	case <-time.After(200 * time.Millisecond):
	}
	watch.Close()
	var released atomic.Int32
	if candidate, e := startWatch(context.Background(), context.Background(), watchOffer(), time.Second, time.Second, func(context.Context) ([]agentwire.Offer, error) {
		return nil, nil
	}, func() { released.Add(1) }); e == nil {
		candidate.Close()
		t.Fatal("unconfirmed initial offer accepted")
	}
	if released.Load() != 1 {
		t.Fatal("failed start retained monitor slot")
	}
}

func TestWatchRequiresEntireExecutionBinding(t *testing.T) {
	for _, change := range []func(*agentwire.Offer){
		func(o *agentwire.Offer) { o.ProtocolVersion++ },
		func(o *agentwire.Offer) { o.JobID = "other" },
		func(o *agentwire.Offer) { o.ExecutionID = strings.Repeat("b", 32) },
		func(o *agentwire.Offer) { o.PolicyID = "other" },
		func(o *agentwire.Offer) { o.SourceID = "other" },
		func(o *agentwire.Offer) { o.RepositoryID = "other" },
		func(o *agentwire.Offer) { o.Operation = "restore" },
	} {
		offer := watchOffer()
		current := offer
		change(&current)
		var released atomic.Int32
		if candidate, e := startWatch(context.Background(), context.Background(), offer, time.Second, time.Second, func(context.Context) ([]agentwire.Offer, error) {
			return []agentwire.Offer{current}, nil
		}, func() { released.Add(1) }); e == nil {
			candidate.Close()
			t.Fatal("changed execution binding accepted")
		}
		if released.Load() != 1 {
			t.Fatal("failed binding check retained slot")
		}
	}
}
