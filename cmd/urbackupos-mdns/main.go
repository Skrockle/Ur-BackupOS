// urbackupos-mdns lets the appliance be found as <name>.local without a DNS
// server. It has its own user, reads nothing of the appliance but its name and
// addresses, and only talks to neighbours in private networks.
package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"ur-backupos/internal/buildinfo"
	"ur-backupos/internal/hostsetup"
	"ur-backupos/internal/mdns"
)

const (
	look       = 5 * time.Second
	takenPause = time.Minute
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		fmt.Println(buildinfo.Current("urbackupos-mdns").Commit)
		return
	}
	if len(os.Args) != 1 {
		fmt.Fprintln(os.Stderr, "usage: urbackupos-mdns")
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	watch(ctx, look, current, serve)
}

// place is one address of the appliance and the name it answers to.
type place struct {
	name    string
	address netip.Prefix
	link    int
}

// current lists the private IPv4 addresses on interfaces that can multicast.
func current() []place {
	name, ok := hostsetup.SystemName()
	links, err := net.Interfaces()
	if !ok || err != nil {
		return nil
	}
	var out []place
	for _, link := range links {
		if link.Flags&(net.FlagUp|net.FlagMulticast) != net.FlagUp|net.FlagMulticast || link.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 {
			continue
		}
		addrs, _ := link.Addrs()
		for _, a := range addrs {
			p, err := netip.ParsePrefix(a.String())
			if err == nil && p.Addr().Is4() && p.Addr().IsPrivate() {
				out = append(out, place{name, p, link.Index})
				break
			}
		}
	}
	return out
}

func serve(ctx context.Context, p place) error {
	r, err := mdns.New(p.name, p.address)
	if err != nil {
		return err
	}
	link, err := net.InterfaceByIndex(p.link)
	if err != nil {
		return err
	}
	conn, err := mdns.Listen(link)
	if err != nil {
		return err
	}
	defer conn.Close()
	return r.Serve(ctx, conn)
}

// watch serves every place and follows changes of name and addresses.
func watch(ctx context.Context, every time.Duration, find func() []place, serve func(context.Context, place) error) {
	running := map[place]context.CancelFunc{}
	ended := make(chan place)
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		now := map[place]bool{}
		for _, p := range find() {
			now[p] = true
			if running[p] != nil {
				continue
			}
			one, cancel := context.WithCancel(ctx)
			running[p] = cancel
			go func() {
				err := serve(one, p)
				if one.Err() == nil {
					fmt.Fprintf(os.Stderr, "%s.local on %s: %v\n", strings.ToLower(p.name), p.address.Addr(), err)
					pause := every
					if errors.Is(err, mdns.ErrTaken) {
						pause = takenPause
					}
					select { // then it starts over
					case <-one.Done():
					case <-time.After(pause):
					}
				}
				select {
				case ended <- p:
				case <-ctx.Done():
				}
			}()
		}
		for p, cancel := range running {
			if !now[p] {
				cancel()
			}
		}
		select {
		case <-ctx.Done():
			for _, cancel := range running {
				cancel()
			}
			return
		case p := <-ended:
			running[p]()
			delete(running, p)
		case <-ticker.C:
		}
	}
}
