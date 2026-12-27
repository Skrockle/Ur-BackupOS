package server

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"time"
)

// ErrAddressMoved ends the server so that its next start takes the new address
// along (appliance-address).
var ErrAddressMoved = errors.New("the appliance has a new address")

// SystemAddresses lists the addresses of all interfaces that are up, without
// loopback.
func SystemAddresses() ([]netip.Addr, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var out []netip.Addr
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			return nil, err
		}
		for _, a := range addrs {
			if prefix, err := netip.ParsePrefix(a.String()); err == nil {
				out = append(out, prefix.Addr().Unmap())
			}
		}
	}
	return out, nil
}

// PickListenAddress returns the one private IPv4 address of the appliance. No
// address or several are an error: the choice is then not ours.
func PickListenAddress(addrs []netip.Addr) (netip.Addr, error) {
	var found []netip.Addr
	for _, a := range addrs {
		if a.Is4() && a.IsPrivate() {
			found = append(found, a)
		}
	}
	if len(found) != 1 {
		return netip.Addr{}, errors.New("expected exactly one private IPv4 address")
	}
	return found[0], nil
}

// addressMoved says whether the server listens on an address that is gone
// while another one has taken its place. A pulled cable alone is no move: the
// listener works again as soon as the address returns.
func addressMoved(current netip.Addr, addrs []netip.Addr) bool {
	for _, a := range addrs {
		if a == current {
			return false
		}
	}
	_, err := PickListenAddress(addrs)
	return err == nil
}

// watchAddress returns once two looks in a row show a moved address, or when
// the context ends.
func watchAddress(ctx context.Context, current netip.Addr, look func() ([]netip.Addr, error), every time.Duration) bool {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for seen := 0; ; {
		select {
		case <-ctx.Done():
			return false
		case <-ticker.C:
		}
		addrs, err := look()
		if err == nil && addressMoved(current, addrs) {
			if seen++; seen == 2 {
				return true
			}
		} else {
			seen = 0
		}
	}
}
