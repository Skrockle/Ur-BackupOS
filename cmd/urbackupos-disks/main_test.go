//go:build linux

package main

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/diskhealth"
	"ur-backupos/internal/storageprov"
	"ur-backupos/internal/testsupport"
)

func TestRun(t *testing.T) {
	now := time.Date(2026, 12, 27, 18, 0, 0, 0, time.UTC)
	devices := []storageprov.Device{
		{Name: "sda", Type: "disk", Serial: "A", Children: []storageprov.Device{{Name: "sda2", Type: "part", Mounts: []string{"", "/"}}}},
		{Name: "sdb", Type: "disk", Serial: "B"},
		{Name: "nvme0n1", Type: "disk", Serial: "C"},
		{Name: "vda", Type: "disk", Serial: "D"},
		{Name: "loop0", Type: "loop"},
		{Name: "sr0", Type: "rom"},
	}
	good := []byte(`{"model_name":"Lab","smart_status":{"passed":true},"temperature":{"current":30}}`)
	type answer struct {
		report []byte
		code   int
		err    error
	}
	answers := map[string]answer{"/dev/sda": {good, 0, nil}, "/dev/sdb": {good, 0, nil}, "/dev/nvme0n1": {nil, -1, errors.New("no answer")}}
	var asked []string
	h := helper{filepath.Join(testsupport.TempDir(t), "status.json"), func(context.Context) ([]storageprov.Device, error) { return devices, nil }, func(_ context.Context, device string) ([]byte, int, error) {
		asked = append(asked, device)
		a := answers[device]
		return a.report, a.code, a.err
	}, func() time.Time { return now }}
	read := func() []diskhealth.Disk {
		t.Helper()
		var log bytes.Buffer
		if code := h.run(context.Background(), &log); code != 0 {
			t.Fatal(code, log.String())
		}
		s, err := diskhealth.Read(h.file, now)
		if err != nil || len(s.Disks) != 3 || !s.At.Equal(now) {
			t.Fatalf("%+v %v", s, err)
		}
		return s.Disks
	}
	d := read()
	if got := strings.Join(asked, " "); got != "/dev/sda /dev/sdb /dev/nvme0n1" {
		t.Fatal(got)
	}
	if !d[0].System || d[1].System || d[0].Verdict() != diskhealth.Good || d[1].Serial != "B" || d[2].Serial != "C" || d[2].Verdict() != diskhealth.Unknown {
		t.Fatalf("%+v", d)
	}

	// A sleeping disk keeps what it said, with the time it said it.
	first := now
	now = now.Add(30 * time.Minute)
	answers["/dev/sdb"] = answer{nil, asleep, nil}
	answers["/dev/nvme0n1"] = answer{nil, asleep, nil}
	d = read()
	if !d[1].Asleep || !d[1].At.Equal(first) || d[1].Verdict() != diskhealth.Good || !d[2].Asleep || !d[2].At.IsZero() || !d[0].At.Equal(now) {
		t.Fatalf("%+v", d)
	}
	now = now.Add(30 * time.Minute)
	answers["/dev/sdb"] = answer{[]byte(`{"smart_status":{"passed":false}}`), 8, nil}
	if d = read(); d[1].Asleep || d[1].Verdict() != diskhealth.Failing {
		t.Fatalf("%+v", d)
	}

	h.observe = func(context.Context) ([]storageprov.Device, error) { return nil, errors.New("no list") }
	if h.run(context.Background(), &bytes.Buffer{}) == 0 {
		t.Fatal("missing list accepted")
	}
}
