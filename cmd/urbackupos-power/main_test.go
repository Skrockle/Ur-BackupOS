package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/hostpower"
	"ur-backupos/internal/strictjson"
)

type fakeHost struct {
	calls  []string
	states string
	unit   string // answer for one service
	fail   bool
}

func (f *fakeHost) run(args ...string) (string, error) {
	f.calls = append(f.calls, strings.Join(args, " "))
	if args[0] == "is-active" && len(args) == 2 {
		return f.unit, nil
	}
	if args[0] == "is-active" {
		return f.states, errors.New("exit 3")
	}
	if f.fail {
		return "", errors.New("exit 1")
	}
	return "", nil
}

func ask(t *testing.T, f *fakeHost, value any) (int, hostpower.Status) {
	t.Helper()
	dir := t.TempDir()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "request.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	code := run([]string{"handle"}, host{dir, "boot-1", f.run}, now, os.Stderr)
	var st hostpower.Status
	if data, err = os.ReadFile(filepath.Join(dir, "status.json")); err != nil || strictjson.Decode(data, &st) != nil {
		t.Fatal("no status", err)
	}
	return code, st
}

var (
	now   = time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	quiet = strings.Repeat("inactive\n", len(hostpower.BusyUnits)-1) + "failed\n"
)

func TestPowerRunsExactlyTheTwoActions(t *testing.T) {
	for action, command := range map[string]string{hostpower.Restart: "--no-block reboot", hostpower.Off: "--no-block poweroff"} {
		f := &fakeHost{states: quiet}
		code, st := ask(t, f, hostpower.Request{Action: action, Actor: "admin", BootID: "boot-1", At: now.Add(-time.Second)})
		if code != 0 || st.State != hostpower.Accepted || st.Actor != "admin" || st.Action != action || st.BootID != "boot-1" || len(f.calls) != 2 || f.calls[1] != command {
			t.Fatal(code, st, f.calls)
		}
	}
	f := &fakeHost{states: quiet, fail: true}
	if code, st := ask(t, f, hostpower.Request{Action: hostpower.Restart, Actor: "admin", BootID: "boot-1", At: now}); code == 0 || st.State != hostpower.Failed || st.Actor != "admin" {
		t.Fatal(code, st)
	}
}

func TestPowerRestartsOnlyTheThreeServices(t *testing.T) {
	for action, unit := range map[string]string{hostpower.RestartServer: "urbackupos-server.service", hostpower.RestartStorage: "rustfs.service", hostpower.RestartTime: "chronyd.service"} {
		request := hostpower.Request{Action: action, Actor: "admin", BootID: "boot-1", At: now}
		f := &fakeHost{states: quiet, unit: "active\n"}
		if code, st := ask(t, f, request); code != 0 || st.State != hostpower.Done || len(f.calls) != 3 || f.calls[1] != "restart "+unit || f.calls[2] != "is-active "+unit {
			t.Fatal(code, st, f.calls)
		}
		for _, f = range []*fakeHost{{states: quiet, unit: "inactive\n"}, {states: quiet, unit: "active\n", fail: true}} {
			if code, st := ask(t, f, request); code == 0 || st.State != hostpower.Failed || st.Action != action {
				t.Fatal(code, st, f.calls)
			}
		}
	}
}

func TestPowerRefusesEverythingElse(t *testing.T) {
	good := hostpower.Request{Action: hostpower.Restart, Actor: "admin", BootID: "boot-1", At: now}
	change := func(f func(*hostpower.Request)) hostpower.Request { r := good; f(&r); return r }
	for name, value := range map[string]any{
		"action":       change(func(r *hostpower.Request) { r.Action = "halt; id" }),
		"other unit":   change(func(r *hostpower.Request) { r.Action = "restart-sshd" }),
		"actor":        change(func(r *hostpower.Request) { r.Actor = "a\nb" }),
		"earlier boot": change(func(r *hostpower.Request) { r.BootID = "boot-0" }),
		"old":          change(func(r *hostpower.Request) { r.At = now.Add(-2 * time.Minute) }),
		"future":       change(func(r *hostpower.Request) { r.At = now.Add(time.Minute) }),
		"unknown field": map[string]any{"action": "restart", "actor": "admin", "boot_id": "boot-1", "at": now,
			"force": true},
	} {
		f := &fakeHost{states: quiet}
		if code, st := ask(t, f, value); code == 0 || st.State != hostpower.Failed || len(f.calls) != 0 {
			t.Fatal("accepted", name, st, f.calls)
		}
	}
	for name, states := range map[string]string{"working helper": strings.Replace(quiet, "inactive", "activating", 1), "missing answer": ""} {
		f := &fakeHost{states: states}
		if code, st := ask(t, f, good); code == 0 || st.State != hostpower.Failed || len(f.calls) != 1 {
			t.Fatal("went down with", name, st, f.calls)
		}
	}
	link := t.TempDir()
	if err := os.Symlink("/etc/hostname", filepath.Join(link, "request.json")); err != nil {
		t.Fatal(err)
	}
	f := &fakeHost{states: quiet}
	if run([]string{"handle"}, host{link, "boot-1", f.run}, now, os.Stderr) == 0 || len(f.calls) != 0 {
		t.Fatal("followed a link")
	}
}
