//go:build linux

package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"ur-backupos/internal/slotswitch"
	"ur-backupos/internal/state"
	"ur-backupos/internal/sysupdate"
)

func (l *lab) install(name string, version int64) {
	l.version = map[slotswitch.Slot]numbered{l.running: {name, version}}
}

func (l *lab) offer(name string, version int64, by sysupdate.Trust) sysupdate.Release {
	r := l.release()
	r.Name, r.Version = name, version
	l.pack(r, by)
	return r
}

func (l *lab) choose(action string) (st sysupdate.ChannelStatus, err error) {
	l.t.Helper()
	h := l.helper()
	l.put("spool/request.json", sysupdate.Request{Action: action, Actor: "admin", BootID: l.id(), At: time.Now()})
	err = h.handle(l.t.Context())
	data, e := os.ReadFile(filepath.Join(l.dir, "spool", sysupdate.ChannelFile))
	if e != nil || json.Unmarshal(data, &st) != nil || !st.Valid() {
		l.t.Fatal("no answer", e)
	}
	return st, err
}

func (l *lab) refused(what, action, reason string) {
	l.t.Helper()
	if st, err := l.ask(action); err == nil || st.Reason != reason {
		l.t.Fatal(what, st, err)
	}
}

func TestChannels(t *testing.T) {
	l := newLab(t)
	dev, err := sysupdate.NewTrust(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	l.install("0.9.2", 20000)
	l.offer("0.9.3-dev.1", 20001, dev)
	if st, err := l.choose(sysupdate.ActionDev); err == nil || st.Channel != sysupdate.Stable || st.Asked != sysupdate.Dev || st.Reason != "no-trust" {
		t.Fatal("image without the key:", st, err)
	}
	l.put("share/update-root-dev.json", l.trust.Root)
	if st, err := l.choose(sysupdate.ActionDev); err == nil || st.Reason != "no-trust" {
		t.Fatal("one key for both channels:", st, err)
	}
	l.put("share/update-root-dev.json", dev.Root)
	l.refused("build on a stable system", sysupdate.ActionCheck, "signature")
	// The console cannot decide it with its own copy.
	l.put("spool/"+sysupdate.ChannelFile, sysupdate.ChannelStatus{Channel: sysupdate.Dev, Asked: sysupdate.Dev, Actor: "admin"})
	l.refused("forged channel", sysupdate.ActionCheck, "signature")

	if st, err := l.choose(sysupdate.ActionDev); err != nil || st.Channel != sysupdate.Dev || st.Actor != "admin" {
		t.Fatal(st, err)
	}
	l.offer("0.9.3", 30000, dev)
	l.refused("stable version under the development key", sysupdate.ActionPrepare, "channel")
	l.offer("0.9.3-dev.1", 20001, l.trust)
	l.refused("build under the stable key", sysupdate.ActionPrepare, "channel")
	if l.written {
		t.Fatal("a refused package was written")
	}
	l.offer("0.9.3", 30000, l.trust)
	if st, err := l.ask(sysupdate.ActionCheck); err != nil {
		t.Fatal("next stable version on the development channel:", st, err)
	}

	// Prepared, then the channel is left: the build must not start.
	l.offer("0.9.3-dev.1", 20001, dev)
	if st, err := l.ask(sysupdate.ActionPrepare); err != nil || st.State != sysupdate.Prepared {
		t.Fatal(st, err)
	}
	if _, err = os.Stat(filepath.Join(l.dir, "own/root-dev.json")); err != nil {
		t.Fatal("newest root of the channel:", err)
	}
	if st, err := l.choose(sysupdate.ActionStable); err != nil || st.Channel != sysupdate.Stable {
		t.Fatal(st, err)
	}
	if l.status().State != sysupdate.Prepared {
		t.Fatal("the choice replaced the status of the package")
	}
	l.refused("start after leaving", sysupdate.ActionStart, "channel")
	if _, err := l.choose(sysupdate.ActionDev); err != nil {
		t.Fatal(err)
	}
	if st, err := l.ask(sysupdate.ActionStart); err != nil || st.State != sysupdate.Trying {
		t.Fatal(st, err)
	}
	if st, err := l.choose(sysupdate.ActionStable); err == nil || st.Channel != sysupdate.Dev || st.Reason != "busy" {
		t.Fatal("changed during a switch:", st, err)
	}
	l.version = map[slotswitch.Slot]numbered{slotswitch.SlotA: {"0.9.2", 20000}, slotswitch.SlotB: {"0.9.3-dev.1", 20001}}
	l.restart()
	if err := errors.Join(l.helper().boot(t.Context()), l.helper().settle(t.Context())); err != nil || l.status().State != sysupdate.Done {
		t.Fatal(l.status(), err)
	}
	// Unreadable means stable.
	l.put("own/"+chosenFile, []byte("{"))
	l.offer("0.9.3-dev.2", 20002, dev)
	l.refused("damaged choice", sysupdate.ActionCheck, "signature")
}

func TestWayBackToStable(t *testing.T) {
	l := newLab(t)
	l.install("0.9.3-dev.4", 20004)
	back := l.offer("0.9.2", 20000, l.trust)
	if st, err := l.ask(sysupdate.ActionPrepare); err != nil || st.State != sysupdate.Prepared {
		t.Fatal(st, err)
	}
	back.StateSchema = state.SchemaVersion - 1
	l.pack(back, l.trust)
	l.written = false
	l.refused("older state schema", sysupdate.ActionPrepare, "schema")
	l.offer("0.9.1", 2, l.trust)
	l.refused("an even older version", sysupdate.ActionPrepare, "not-newer")
	if l.written {
		t.Fatal("written")
	}
	l.offer("0.9.3", 30000, l.trust)
	if st, err := l.ask(sysupdate.ActionCheck); err != nil {
		t.Fatal("forward:", st, err)
	}
}
