package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/networkprov"
)

type fakeNM struct{ calls []string }

func (f *fakeNM) Run(_ context.Context, name string, args ...string) ([]byte, error) {
	line := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, line)
	switch {
	case strings.Contains(line, "GetDeviceByIpIface"):
		return []byte(`{"type":"o","data":["/org/freedesktop/NetworkManager/Devices/2"]}`), nil
	case strings.Contains(line, "CheckpointCreate"):
		return []byte(`{"type":"o","data":["/org/freedesktop/NetworkManager/Checkpoint/1"]}`), nil
	case strings.Contains(line, "IP4.ADDRESS"):
		return []byte("192.168.1.30/24\n"), nil
	}
	return nil, nil
}

var wanted = networkprov.Config{Interface: "enp1s0", Mode: networkprov.ModeStatic, Address: "192.168.1.30/24", Gateway: "192.168.1.1"}

func fixture(t *testing.T) layout {
	t.Helper()
	base := t.TempDir()
	l := layout{spool: filepath.Join(base, "spool"), trial: filepath.Join(base, "run", "trial.json"), saved: filepath.Join(base, "system", "network.json"), profiles: filepath.Join(base, "nm"), classNet: filepath.Join(base, "net")}
	for _, dir := range []string{l.spool, filepath.Dir(l.trial), filepath.Dir(l.saved), filepath.Join(l.classNet, "enp1s0", "device"), filepath.Join(l.classNet, "br0")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return l
}

func ask(t *testing.T, l layout, nm *fakeNM, req any, now time.Time) (int, status) {
	t.Helper()
	data, ok := req.(string)
	if !ok {
		raw, _ := json.Marshal(req)
		data = string(raw)
	}
	if err := os.WriteFile(filepath.Join(l.spool, "request.json"), []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	code := run([]string{"handle"}, l, nm, now, &bytes.Buffer{})
	return code, readStatus(t, l)
}

func readStatus(t *testing.T, l layout) status {
	t.Helper()
	var st status
	data, err := os.ReadFile(filepath.Join(l.spool, "status.json"))
	if err != nil || json.Unmarshal(data, &st) != nil {
		t.Fatal(err)
	}
	return st
}

func TestApplyConfirmAndSystemStart(t *testing.T) {
	l, nm, now := fixture(t), &fakeNM{}, time.Now().UTC()
	digest := networkprov.Digest(wanted)
	code, st := ask(t, l, nm, request{Action: "apply", Actor: "admin", Config: wanted, Digest: digest}, now)
	if code != 0 || st.State != "trial" || st.Address != "192.168.1.30" || st.ExpiresAt == nil || st.Saved != nil {
		t.Fatal(code, st)
	}
	// Nothing lasts before the confirmation.
	if _, err := os.Stat(l.saved); err == nil {
		t.Fatal("saved without confirmation")
	}
	if code, st = ask(t, l, nm, request{Action: "apply", Actor: "admin", Config: wanted, Digest: digest}, now); code == 0 || !strings.Contains(st.Error, "still on trial") {
		t.Fatal("second change during a trial", st)
	}
	if code, st = ask(t, l, nm, request{Action: "confirm", Actor: "admin", Digest: "other"}, now); code == 0 {
		t.Fatal("confirmed another setup", st)
	}
	if code, st = ask(t, l, nm, request{Action: "confirm", Actor: "other", Digest: digest}, now); code != 0 || st.Actor != "other" || st.State != "saved" || st.Saved == nil || st.Saved.Address != wanted.Address {
		t.Fatal(code, st)
	}
	if code, _ = ask(t, l, nm, request{Action: "confirm", Actor: "admin", Digest: digest}, now); code == 0 {
		t.Fatal("confirmed twice")
	}
	// After a restart /run is empty; the saved setup comes back first.
	if err := os.RemoveAll(l.profiles); err != nil {
		t.Fatal(err)
	}
	calls := len(nm.calls)
	if run([]string{"restore"}, l, nm, now, &bytes.Buffer{}) != 0 || len(nm.calls) != calls {
		t.Fatal("restore failed or talked to NetworkManager")
	}
	files, _ := filepath.Glob(filepath.Join(l.profiles, "*.nmconnection"))
	if len(files) != 1 || readStatus(t, l).State != "saved" {
		t.Fatal(files)
	}
	if data, _ := os.ReadFile(files[0]); !strings.Contains(string(data), "address1=192.168.1.30/24") {
		t.Fatal(string(data))
	}
}

func TestAnExpiredTrialCannotBeConfirmed(t *testing.T) {
	l, nm, now := fixture(t), &fakeNM{}, time.Now().UTC()
	digest := networkprov.Digest(wanted)
	if code, _ := ask(t, l, nm, request{Action: "apply", Actor: "admin", Config: wanted, Digest: digest}, now); code != 0 {
		t.Fatal("apply")
	}
	if code, _ := ask(t, l, nm, request{Action: "confirm", Actor: "admin", Digest: digest}, now.Add(networkprov.TrialSeconds*time.Second)); code == 0 {
		t.Fatal("confirmed after the end")
	}
	if _, err := os.Stat(l.saved); err == nil {
		t.Fatal("saved an expired trial")
	}
}

func TestRevertRestoresAtOnce(t *testing.T) {
	l, nm, now := fixture(t), &fakeNM{}, time.Now().UTC()
	digest := networkprov.Digest(wanted)
	ask(t, l, nm, request{Action: "apply", Actor: "admin", Config: wanted, Digest: digest}, now)
	if code, st := ask(t, l, nm, request{Action: "revert", Actor: "admin", Digest: digest}, now); code != 0 || st.State != "reverted" || !strings.Contains(strings.Join(nm.calls, "\n"), "CheckpointRollback") {
		t.Fatal(st)
	}
}

func TestHandleRefusesBadRequestsWithoutRunningAnything(t *testing.T) {
	l, nm := fixture(t), &fakeNM{}
	bridge := wanted
	bridge.Interface = "br0"
	public := wanted
	public.Address = "203.0.113.5/24"
	for name, req := range map[string]any{
		"unknown field":  `{"action":"apply","actor":"admin","x":1}`,
		"not json":       `reboot`,
		"no actor":       request{Action: "apply", Config: wanted, Digest: networkprov.Digest(wanted)},
		"actor text":     request{Action: "apply", Actor: "a\nb", Config: wanted, Digest: networkprov.Digest(wanted)},
		"unknown action": request{Action: "flush", Actor: "admin"},
		"wrong digest":   request{Action: "apply", Actor: "admin", Config: wanted, Digest: "x"},
		"public address": request{Action: "apply", Actor: "admin", Config: public, Digest: networkprov.Digest(public)},
		"not physical":   request{Action: "apply", Actor: "admin", Config: bridge, Digest: networkprov.Digest(bridge)},
		"no trial":       request{Action: "confirm", Actor: "admin", Digest: networkprov.Digest(wanted)},
	} {
		if code, st := ask(t, l, nm, req, time.Now().UTC()); code == 0 || st.State != "failed" {
			t.Fatal("accepted", name)
		}
	}
	request := filepath.Join(l.spool, "request.json")
	os.Remove(request)
	if err := os.Symlink(filepath.Join(l.spool, "status.json"), request); err != nil {
		t.Fatal(err)
	}
	if run([]string{"handle"}, l, nm, time.Now().UTC(), &bytes.Buffer{}) == 0 || len(nm.calls) != 0 {
		t.Fatal("followed a link or ran commands", nm.calls)
	}
}

func TestSystemStartWithoutOrWithABrokenSetupFallsBackToDHCP(t *testing.T) {
	l := fixture(t)
	if run([]string{"restore"}, l, &fakeNM{}, time.Now().UTC(), &bytes.Buffer{}) != 0 || readStatus(t, l).State != "default" {
		t.Fatal("no setup is no error")
	}
	if err := os.WriteFile(l.saved, []byte(`{"interface":"enp1s0","mode":"static","address":"1.2.3.4/24"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if run([]string{"restore"}, l, &fakeNM{}, time.Now().UTC(), &bytes.Buffer{}) == 0 {
		t.Fatal("broken setup accepted")
	}
	if files, _ := filepath.Glob(filepath.Join(l.profiles, "*")); len(files) != 0 {
		t.Fatal(files)
	}
}

func TestResetGoesBackToDHCP(t *testing.T) {
	l, nm := fixture(t), &fakeNM{}
	reset := func() (int, status) {
		code := run([]string{"reset"}, l, nm, time.Now().UTC(), &bytes.Buffer{})
		return code, readStatus(t, l)
	}
	if code, st := reset(); code != 0 || st.State != "default" || len(nm.calls) != 0 {
		t.Fatal("nothing to reset", code, st, nm.calls)
	}
	data, _ := json.Marshal(wanted)
	if err := os.WriteFile(l.saved, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if code := run([]string{"restore"}, l, nm, time.Now().UTC(), &bytes.Buffer{}); code != 0 {
		t.Fatal("restore", code)
	}
	code, st := reset()
	calls := strings.Join(nm.calls, "\n")
	if code != 0 || st.State != "default" || st.Actor != "local-admin" || st.Saved != nil || !strings.Contains(calls, "connection reload") || !strings.Contains(calls, "ifname enp1s0") {
		t.Fatal(code, st, calls)
	}
	left, _ := filepath.Glob(filepath.Join(l.profiles, "*"))
	if len(left) != 1 {
		t.Fatal("profiles", left)
	}
	if text, _ := os.ReadFile(left[0]); strings.Contains(string(text), "192.168.1.30") || !strings.Contains(string(text), "method=auto") {
		t.Fatal(string(text))
	}
	if saved, err := readSaved(l.saved); saved != nil || err != nil {
		t.Fatal("still saved", err)
	}
	if err := os.WriteFile(l.saved, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, st = reset(); code != 0 || st.State != "default" {
		t.Fatal("broken setup", code, st)
	}
}
