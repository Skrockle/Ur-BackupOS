package server

import (
	"context"
	"errors"
	"net/netip"
	"testing"
	"time"
)

func TestWatchAddressEndsOnlyOnARealMove(t *testing.T) {
	list := func(values ...string) []netip.Addr {
		var out []netip.Addr
		for _, v := range values {
			out = append(out, netip.MustParseAddr(v))
		}
		return out
	}
	current := netip.MustParseAddr("192.168.1.20")
	for name, addrs := range map[string][]netip.Addr{"still there": list("192.168.1.20", "10.0.0.5"), "cable pulled": nil, "several others": list("10.0.0.5", "10.0.0.6"), "public only": list("203.0.113.5")} {
		if addressMoved(current, addrs) {
			t.Fatal(name)
		}
	}
	// One look with the new address is not enough; an error is no move.
	looks := []func() ([]netip.Addr, error){
		func() ([]netip.Addr, error) { return list("192.168.7.4"), nil },
		func() ([]netip.Addr, error) { return nil, errors.New("busy") },
		func() ([]netip.Addr, error) { return list("192.168.7.4"), nil },
		func() ([]netip.Addr, error) { return list("192.168.7.4"), nil },
	}
	n := 0
	moved := watchAddress(context.Background(), current, func() ([]netip.Addr, error) { n++; return looks[n-1]() }, time.Millisecond)
	if !moved || n != 4 {
		t.Fatal(moved, n)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if watchAddress(ctx, current, func() ([]netip.Addr, error) { return nil, nil }, time.Hour) {
		t.Fatal("moved after the end")
	}
}
