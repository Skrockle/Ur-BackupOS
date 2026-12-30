//go:build linux

package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"ur-backupos/internal/slotswitch"
	"ur-backupos/internal/spool"
	"ur-backupos/internal/strictjson"
	"ur-backupos/internal/sysupdate"
)

// chosenFile is root-owned. The console gets a copy to show, never to decide.
const chosenFile = "channel.json"

type chosen struct {
	Channel string `json:"channel"`
}

// channel is the one an administrator chose. Whatever cannot be read means
// Stable: the key of the development builds counts only on request.
func (h *helper) channel() string {
	var c chosen
	data, err := os.ReadFile(filepath.Join(h.own, chosenFile))
	if err == nil && strictjson.Decode(data, &c) == nil && c.Channel == sysupdate.Dev {
		return sysupdate.Dev
	}
	return sysupdate.Stable
}

// rootFiles names the root in the image and the newest one that was seen.
func rootFiles(channel string) (shipped, stored string) {
	if channel == sysupdate.Dev {
		return "update-root-dev.json", "root-dev.json"
	}
	return "update-root.json", "root.json"
}

func (h *helper) root(channel string) (sysupdate.Trusted, error) {
	shippedFile, storedFile := rootFiles(channel)
	t := sysupdate.Trusted{Channel: channel}
	shipped, err := os.ReadFile(filepath.Join(h.share, shippedFile))
	if err != nil {
		return t, sysupdate.ErrNoTrust
	}
	stored, err := os.ReadFile(filepath.Join(h.own, storedFile))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return t, err
	}
	t.Root, err = sysupdate.NewestRoot(shipped, stored)
	return t, err
}

// trusted are the roots that count now. Stable versions are always welcome; a
// development root that is missing or shares a key with the stable one is not.
func (h *helper) trusted() ([]sysupdate.Trusted, error) {
	stable, err := h.root(sysupdate.Stable)
	if err != nil {
		return nil, err
	}
	out := []sysupdate.Trusted{stable}
	if h.channel() == sysupdate.Dev {
		if dev, err := h.root(sysupdate.Dev); err == nil && !sysupdate.SameRoot(stable.Root, dev.Root) {
			out = append(out, dev)
		}
	}
	return out, nil
}

// choose stores the channel and answers. An open switch keeps its channel.
func (h *helper) choose(req sysupdate.Request) error {
	want := sysupdate.Stable
	if req.Action == sysupdate.ActionDev {
		want = sysupdate.Dev
	}
	err := h.mayChoose(want)
	if err == nil {
		var data []byte
		if data, err = json.Marshal(chosen{want}); err == nil {
			err = replace(filepath.Join(h.own, chosenFile), data)
		}
	}
	answer := sysupdate.ChannelStatus{Channel: h.channel(), Asked: want, Actor: req.Actor, At: h.now()}
	if err != nil {
		answer.Reason = sysupdate.Reason(err)
	}
	return errors.Join(err, spool.Write(filepath.Join(h.spool, sysupdate.ChannelFile), answer, 0o644))
}

func (h *helper) mayChoose(want string) error {
	j, err := h.machine.Journal()
	if err != nil {
		return err
	}
	if j.Step != slotswitch.StepIdle && j.Step != slotswitch.StepDone {
		return sysupdate.ErrBusy
	}
	if want == sysupdate.Stable {
		return nil
	}
	stable, err := h.root(sysupdate.Stable)
	if err != nil {
		return err
	}
	dev, err := h.root(sysupdate.Dev)
	if err == nil && sysupdate.SameRoot(stable.Root, dev.Root) {
		err = sysupdate.ErrNoTrust
	}
	return err
}
