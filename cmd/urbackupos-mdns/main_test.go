package main

import (
	"context"
	"errors"
	"net/netip"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"ur-backupos/internal/mdns"
)

func TestWatchFollowsNameAndAddress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		first := place{"nas", netip.MustParsePrefix("192.168.1.20/24"), 2}
		found := []place{first}
		runs, open := map[place]int{}, map[place]bool{}
		fail := error(nil)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() {
			defer close(done)
			watch(ctx, look, func() []place { mu.Lock(); defer mu.Unlock(); return found }, func(ctx context.Context, p place) error {
				mu.Lock()
				runs[p]++
				open[p] = true
				err := fail
				mu.Unlock()
				if err == nil {
					<-ctx.Done()
				}
				mu.Lock()
				defer mu.Unlock()
				open[p] = false
				return err
			})
		}()
		check := func(p place, n int, on bool) {
			t.Helper()
			mu.Lock()
			defer mu.Unlock()
			if runs[p] != n || open[p] != on {
				t.Fatal(p, runs[p], open[p])
			}
		}
		time.Sleep(time.Minute)
		check(first, 1, true)
		second := place{"keller", first.address, 2}
		mu.Lock()
		found = []place{second}
		mu.Unlock()
		time.Sleep(11 * time.Second)
		check(first, 1, false)
		check(second, 1, true)
		// A taken name is tried again after a while, not all the time.
		mu.Lock()
		found, fail = []place{first}, mdns.ErrTaken
		mu.Unlock()
		time.Sleep(50 * time.Second)
		check(first, 2, false)
		time.Sleep(30 * time.Second)
		check(first, 3, false)
		mu.Lock()
		fail = errors.New("network is down")
		mu.Unlock()
		time.Sleep(3 * time.Minute)
		mu.Lock()
		if runs[first] < 10 {
			t.Error(runs[first])
		}
		mu.Unlock()
		cancel()
		<-done
	})
}
