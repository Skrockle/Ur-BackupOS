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
// Stable: development builds are taken only on request.
func (h *helper) channel() string {
	var c chosen
	data, err := os.ReadFile(filepath.Join(h.own, chosenFile))
	if err == nil && strictjson.Decode(data, &c) == nil && c.Channel == sysupdate.Dev {
		return sysupdate.Dev
	}
	return sysupdate.Stable
}

// choose stores the channel and answers. An open switch keeps its channel.
func (h *helper) choose(req sysupdate.Request) error {
	want := sysupdate.Stable
	if req.Action == sysupdate.ActionDev {
		want = sysupdate.Dev
	}
	err := h.mayChoose()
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

func (h *helper) mayChoose() error {
	j, err := h.machine.Journal()
	if err == nil && j.Step != slotswitch.StepIdle && j.Step != slotswitch.StepDone {
		err = sysupdate.ErrBusy
	}
	return err
}
