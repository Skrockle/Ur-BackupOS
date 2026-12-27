// urbackupos-firewall is the narrow privileged helper for the access policy of
// the appliance. It runs only nft with a fixed path and its own ruleset.
//
//	urbackupos-firewall handle   (one request of the server)
//	urbackupos-firewall restore  (at system start)
//	urbackupos-firewall reset    (emergency menu at the device: default rule)
//
// Until restore ran, the image lets nobody in. A missing or broken setup leads
// to the default rule, never to a closed console.
package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"ur-backupos/internal/firewallprov"
	"ur-backupos/internal/identifiers"
	"ur-backupos/internal/spool"
	"ur-backupos/internal/strictjson"
)

type layout struct{ spool, saved string }

var appliance = layout{spool: "/var/lib/urbackupos-firewall", saved: "/srv/ubos/system/firewall.json"}

type request struct {
	Actor  string              `json:"actor"`
	Client string              `json:"client"` // address of the asking browser
	Policy firewallprov.Policy `json:"policy"`
}

type status struct {
	Actor  string              `json:"actor,omitempty"`
	State  string              `json:"state"`  // default | saved | failed
	Policy firewallprov.Policy `json:"policy"` // what is in force
	At     time.Time           `json:"at"`
	Error  string              `json:"error,omitempty"`
}

type loader func(rules []byte) error

func nft(rules []byte) error {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/sbin/nft", "-f", "-")
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin", "LC_ALL=C"}
	cmd.Stdin = bytes.NewReader(rules)
	return cmd.Run()
}

func main() { os.Exit(run(os.Args[1:], appliance, nft, time.Now().UTC(), os.Stderr)) }

// readSaved returns the default without a saved policy, and with an error for
// a broken one.
func readSaved(path string) (p firewallprov.Policy, saved bool, err error) {
	data, err := spool.Read(path, 4<<10)
	if errors.Is(err, os.ErrNotExist) {
		return firewallprov.Default(), false, nil
	}
	if err == nil {
		err = strictjson.Decode(data, &p)
	}
	if err == nil {
		p, err = firewallprov.Normalize(p)
	}
	if err != nil {
		return firewallprov.Default(), false, errors.New("saved policy unreadable, the default rule applies")
	}
	return p, true, nil
}

func run(args []string, l layout, load loader, now time.Time, stderr io.Writer) int {
	var st status
	var err error
	switch {
	case len(args) == 1 && args[0] == "handle":
		st, err = handle(l, load, stderr)
	case len(args) == 1 && args[0] == "restore":
		st, err = restore(l, load)
	case len(args) == 1 && args[0] == "reset":
		st, err = reset(l, load)
	default:
		fmt.Fprintln(stderr, "usage: urbackupos-firewall {handle|restore|reset}")
		return 2
	}
	st.At = now
	if err != nil {
		st.State, st.Error = "failed", err.Error()
		fmt.Fprintln(stderr, "error:", err)
	}
	if spool.Write(filepath.Join(l.spool, "status.json"), st, 0o644) != nil {
		fmt.Fprintln(stderr, "error: status not written")
		return 1
	}
	if err != nil {
		return 1
	}
	return 0
}

func restore(l layout, load loader) (status, error) {
	policy, saved, readErr := readSaved(l.saved)
	st := status{State: "default", Policy: policy}
	if saved {
		st.State = "saved"
	}
	if load(firewallprov.Ruleset(policy)) != nil {
		return st, errors.New("rules not loaded, the ports stay closed")
	}
	return st, readErr
}

// reset opens both ports again. The setup before stays next to it.
func reset(l layout, load loader) (status, error) {
	if err := os.Rename(l.saved, l.saved+".old"); err != nil && !errors.Is(err, os.ErrNotExist) {
		return status{Actor: identifiers.LocalAdmin}, errors.New("saved policy not removed")
	}
	st, err := restore(l, load)
	st.Actor = identifiers.LocalAdmin
	return st, err
}

func handle(l layout, load loader, stderr io.Writer) (st status, err error) {
	before, _, _ := readSaved(l.saved)
	st.Policy = before
	data, err := spool.Read(filepath.Join(l.spool, "request.json"), 4<<10)
	var req request
	if err != nil || strictjson.Decode(data, &req) != nil || !identifiers.Valid(req.Actor) {
		return st, errors.New("invalid request")
	}
	st.Actor = req.Actor
	fmt.Fprintf(stderr, "request by %s\n", req.Actor)
	policy, err := firewallprov.Normalize(req.Policy)
	if err != nil {
		return st, err
	}
	client, err := netip.ParseAddr(req.Client)
	if err != nil || !policy.Web.Allows(client) {
		return st, errors.New("the policy would lock out the asking browser")
	}
	if load(firewallprov.Ruleset(policy)) != nil {
		// nft loads all or nothing: the rules before still apply.
		return st, errors.New("rules not loaded")
	}
	if spool.Write(l.saved, policy, 0o600) != nil {
		if load(firewallprov.Ruleset(before)) != nil {
			st.Policy = policy
		}
		return st, errors.New("policy not saved")
	}
	st.State, st.Policy = "saved", policy
	return st, nil
}
