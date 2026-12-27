package networkprov

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNormalizeAcceptsOnlyUsablePrivateSetups(t *testing.T) {
	good := Config{Interface: "enp1s0", Mode: ModeStatic, Address: "192.168.1.20/24", Gateway: "192.168.1.1", DNS: []string{"192.168.1.1", "9.9.9.9"}}
	if got, err := Normalize(good); err != nil || Digest(got) != Digest(good) {
		t.Fatal(got, err)
	}
	if _, err := Normalize(Config{Interface: "eth0", Mode: ModeDHCP}); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*Config){
		"no interface":      func(c *Config) { c.Interface = "" },
		"loopback":          func(c *Config) { c.Interface = "lo" },
		"path in interface": func(c *Config) { c.Interface = "../x" },
		"line in interface": func(c *Config) { c.Interface = "e\nx" },
		"option":            func(c *Config) { c.Interface = "-x" },
		"mode":              func(c *Config) { c.Mode = "manual" },
		"dhcp with address": func(c *Config) { c.Mode = ModeDHCP },
		"public":            func(c *Config) { c.Address = "203.0.113.5/24" },
		"ipv6":              func(c *Config) { c.Address = "fd00::5/64" },
		"no prefix":         func(c *Config) { c.Address = "192.168.1.20" },
		"network":           func(c *Config) { c.Address = "192.168.1.0/24" },
		"broadcast":         func(c *Config) { c.Address = "192.168.1.255/24" },
		"single host":       func(c *Config) { c.Address = "192.168.1.20/32" },
		"gateway outside":   func(c *Config) { c.Gateway = "192.168.2.1" },
		"gateway itself":    func(c *Config) { c.Gateway = "192.168.1.20" },
		"gateway broadcast": func(c *Config) { c.Gateway = "192.168.1.255" },
		"dns text":          func(c *Config) { c.DNS = []string{"1.1.1.1;x"} },
		"dns loopback":      func(c *Config) { c.DNS = []string{"127.0.0.1"} },
		"dns twice":         func(c *Config) { c.DNS = []string{"1.1.1.1", "1.1.1.1"} },
		"dns many":          func(c *Config) { c.DNS = []string{"1.1.1.1", "1.1.1.2", "1.1.1.3", "1.1.1.4"} },
	} {
		bad := good
		change(&bad)
		if _, err := Normalize(bad); err == nil {
			t.Fatal("accepted", name)
		}
	}
}

func TestKeyfile(t *testing.T) {
	got := string(Keyfile(Config{Interface: "enp1s0", Mode: ModeStatic, Address: "192.168.1.20/24", Gateway: "192.168.1.1", DNS: []string{"192.168.1.1", "9.9.9.9"}}, "u"))
	for _, line := range []string{"interface-name=enp1s0", "method=manual", "address1=192.168.1.20/24", "gateway=192.168.1.1", "dns=192.168.1.1;9.9.9.9;"} {
		if !strings.Contains(got, line+"\n") {
			t.Fatalf("missing %q in\n%s", line, got)
		}
	}
	if got = string(Keyfile(Config{Interface: "enp1s0", Mode: ModeDHCP}, "u")); !strings.Contains(got, "[ipv4]\nmay-fail=false\nmethod=auto\n") || strings.Contains(got, "address1") {
		t.Fatal(got)
	}
}

// fakeNM answers like busctl and nmcli and can fail at one call.
type fakeNM struct {
	calls   []string
	late    int // empty answers before the address shows up
	fail    string
	address string
}

func (f *fakeNM) Run(_ context.Context, name string, args ...string) ([]byte, error) {
	line := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, line)
	if f.fail != "" && strings.Contains(line, f.fail) {
		return nil, errors.New("exit 1")
	}
	switch {
	case strings.Contains(line, "GetDeviceByIpIface"):
		return []byte(`{"type":"o","data":["/org/freedesktop/NetworkManager/Devices/2"]}`), nil
	case strings.Contains(line, "CheckpointCreate"):
		return []byte(`{"type":"o","data":["/org/freedesktop/NetworkManager/Checkpoint/1"]}`), nil
	case strings.Contains(line, "IP4.ADDRESS"):
		if f.late > 0 {
			f.late--
			return []byte("\n"), nil
		}
		return []byte(f.address + "\n"), nil
	}
	return nil, nil
}

func (f *fakeNM) saw(part string) bool { return strings.Contains(strings.Join(f.calls, "\n"), part) }

var static = Config{Interface: "enp1s0", Mode: ModeStatic, Address: "192.168.1.30/24"}

func TestStartConfirmAndRevert(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	old, err := WriteProfile(dir, Config{Interface: "enp1s0", Mode: ModeDHCP})
	if err != nil {
		t.Fatal(err)
	}
	nm := &fakeNM{address: "192.168.1.30/24"}
	trial, err := Start(ctx, nm, dir, static)
	if err != nil || trial.Address != "192.168.1.30" || trial.UUID == old {
		t.Fatal(trial, err)
	}
	if !strings.Contains(nm.calls[1], "CheckpointCreate aouu 1 /org/freedesktop/NetworkManager/Devices/2 165 2") || !strings.Contains(nm.calls[len(nm.calls)-1], "CheckpointAdjustRollbackTimeout ou /org/freedesktop/NetworkManager/Checkpoint/1 120") {
		t.Fatal(nm.calls)
	}
	// The old profile stays until the change is confirmed.
	if len(profiles(dir)) != 2 {
		t.Fatal(profiles(dir))
	}
	if info, err := os.Stat(profilePath(dir, trial.UUID)); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatal("profile readable by others", err)
	}
	if err = Confirm(ctx, nm, dir, trial); err != nil || !nm.saw("CheckpointDestroy o /org/freedesktop/NetworkManager/Checkpoint/1") || !nm.saw("connection delete uuid "+old) {
		t.Fatal(err, nm.calls)
	}
	if left := profiles(dir); len(left) != 1 || left[0] != trial.UUID {
		t.Fatal(left)
	}
	second, err := Start(ctx, nm, dir, static)
	if err != nil {
		t.Fatal(err)
	}
	if err = Revert(ctx, nm, dir, second); err != nil || !nm.saw("CheckpointRollback") {
		t.Fatal(err)
	}
	if left := profiles(dir); len(left) != 1 || left[0] != trial.UUID {
		t.Fatal(left)
	}
}

// Seen with NetworkManager 1.56: the address appears shortly after "up".
func TestStartWaitsForTheAddress(t *testing.T) {
	addressPause = 0
	nm := &fakeNM{address: "192.168.1.30/24", late: 3}
	if trial, err := Start(context.Background(), nm, t.TempDir(), static); err != nil || trial.Address != "192.168.1.30" {
		t.Fatal(trial, err)
	}
}

func TestStartRollsBackOnEveryFailure(t *testing.T) {
	addressPause = 0
	for _, fail := range []string{"connection load", "connection up", "IP4.ADDRESS", "CheckpointAdjust"} {
		dir := t.TempDir()
		nm := &fakeNM{address: "192.168.1.30/24", fail: fail}
		if _, err := Start(context.Background(), nm, dir, static); err == nil || !nm.saw("CheckpointRollback") || len(profiles(dir)) != 0 {
			t.Fatal(fail, err, nm.calls)
		}
	}
	for _, address := range []string{"", "203.0.113.9/24", "192.168.1.31/24", "fd00::1/64"} {
		nm := &fakeNM{address: address}
		if _, err := Start(context.Background(), nm, t.TempDir(), static); err == nil || !nm.saw("CheckpointRollback") {
			t.Fatal("kept", address, err)
		}
	}
	for _, fail := range []string{"GetDeviceByIpIface", "CheckpointCreate"} {
		nm := &fakeNM{fail: fail}
		if _, err := Start(context.Background(), nm, t.TempDir(), static); err == nil || nm.saw("nmcli") {
			t.Fatal("changed something without a checkpoint", fail)
		}
	}
}

func TestConfirmFailsOnceTheCheckpointIsGone(t *testing.T) {
	dir := t.TempDir()
	keep, err := WriteProfile(dir, static)
	if err != nil {
		t.Fatal(err)
	}
	nm := &fakeNM{fail: "CheckpointDestroy"}
	if err := Confirm(context.Background(), nm, dir, Trial{UUID: "x", Checkpoint: "/org/freedesktop/NetworkManager/Checkpoint/1"}); err == nil || nm.saw("delete") {
		t.Fatal("confirmed a trial that is over", err)
	}
	if err := Confirm(context.Background(), nm, dir, Trial{Checkpoint: "/other; x"}); err == nil {
		t.Fatal("foreign object accepted")
	}
	if _, err := os.Stat(filepath.Join(dir, profilePrefix+keep+profileSuffix)); err != nil {
		t.Fatal(err)
	}
}
