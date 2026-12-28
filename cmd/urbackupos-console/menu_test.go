//go:build linux

package main

import (
	"bufio"
	"bytes"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/secrets"
)

type lab struct {
	m        menu
	out      bytes.Buffer
	ran      []string
	rescued  []string
	fail     string
	busy     string
	answer   rescued
	waits    int
	key      string
	addrs    []netip.Addr
	received error
}

func newLab(t *testing.T, ready bool) *lab {
	t.Helper()
	dir, identity := t.TempDir(), filepath.Join(t.TempDir(), "recovery")
	if err := secrets.InitializeIdentity(identity); err != nil {
		t.Fatal(err)
	}
	l := &lab{busy: "inactive", answer: rescued{Password: "aaaaa-bbbbb-ccccc-ddddd", Administrators: []string{"admin"}}, addrs: []netip.Addr{netip.MustParseAddr("192.168.1.5")}}
	l.key, _ = secrets.ReadIdentity(filepath.Join(identity, "identity.txt"))
	recipient, _ := os.ReadFile(filepath.Join(identity, "recipient.txt"))
	f := files{recipient: filepath.Join(dir, "recipient.txt"), config: filepath.Join(dir, "server.json"), serverDir: dir, unconfirmed: filepath.Join(dir, "unconfirmed"), setup: filepath.Join(dir, "setup.env"), hostname: filepath.Join(dir, "hostname"), full: filepath.Join(dir, "ledger-full")}
	write := func(path, text string) {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(f.recipient, string(recipient))
	write(f.hostname, "keller\x1b[31m\n")
	if ready {
		write(f.config, `{"browser_origin":"https://192.168.1.5:9301","certificate_file":"/etc/shadow","other":1}`)
	}
	l.m = menu{files: f, out: &l.out,
		systemctl: func(args ...string) (string, error) {
			line := strings.Join(args, " ")
			if strings.HasPrefix(line, "is-active urbackupos-pool.service") {
				return strings.Repeat(l.busy+"\n", len(args)-1), nil
			}
			if args[0] == "is-active" {
				return "active\n", nil
			}
			l.ran = append(l.ran, line)
			if l.fail != "" && strings.Contains(line, l.fail) {
				return "", errors.New("exit 1")
			}
			return "", nil
		},
		rescue:    func(id string) (rescued, error) { l.rescued = append(l.rescued, id); return l.answer, l.received },
		addresses: func() ([]netip.Addr, error) { return l.addrs, nil },
		pause:     func(time.Duration) { l.waits++ },
	}
	return l
}

// types runs the menu until the input ends and returns the screen.
func (l *lab) types(lines ...string) string {
	l.out.Reset()
	l.ran, l.rescued, l.waits = nil, nil, 0
	l.m.in = bufio.NewReader(strings.NewReader(strings.Join(lines, "\n") + "\n"))
	for l.m.round() {
	}
	return l.out.String()
}

func TestOpenChoicesNeedOnlyAConfirmation(t *testing.T) {
	l := newLab(t, true)
	screen := l.types("")
	if !strings.Contains(screen, "https://192.168.1.5:9301") || !strings.Contains(screen, "keller?[31m") || strings.Contains(screen, "keller\x1b") || !strings.Contains(screen, "Certificate SHA-256:\n  unbekannt") {
		t.Fatal(screen)
	}
	for choice, want := range map[string]string{"2": "start urbackupos-network-reset.service", "3": "--no-block reboot", "4": "--no-block poweroff"} {
		l.types(choice, "")
		if len(l.ran) != 0 {
			t.Fatal("ran without confirmation", l.ran)
		}
		if l.types(choice, "1"); strings.Join(l.ran, "|") != want {
			t.Fatal(choice, l.ran)
		}
	}
	l.busy = "activating"
	if screen = l.types("3", "1"); len(l.ran) != 0 || !strings.Contains(screen, "system task is still running") {
		t.Fatal("restart during a system task", l.ran)
	}
	l.types("9", "; reboot", strings.Repeat("3", 9000))
	if len(l.ran) != 0 {
		t.Fatal(l.ran)
	}
}

func TestAccessNeedsTheRecoveryKey(t *testing.T) {
	l := newLab(t, true)
	other := newLab(t, true).key
	for _, wrong := range []string{"", other, l.key[:len(l.key)-1], "1"} {
		for _, choice := range []string{"5", "6"} {
			if l.types(choice, wrong, "", "1"); len(l.rescued) != 0 || len(l.ran) != 0 {
				t.Fatal("passed", choice, l.ran, l.rescued)
			}
		}
	}
	if screen := l.types("5", other); l.waits != 1 || !strings.Contains(screen, "Wrong key") {
		t.Fatal("no pause after a wrong key")
	}
	// A German keyboard on the US layout of the console.
	german := strings.NewReplacer("Y", "z", "Z", "y", "-", "/").Replace(l.key)
	for _, typed := range []string{l.key, strings.ToLower(l.key), german, l.key[len("AGE-SECRET-KEY-"):20] + " " + l.key[20:]} {
		if l.types("6", typed, "1"); strings.Join(l.ran, "|") != "start urbackupos-firewall-reset.service" {
			t.Fatal(typed[:4], l.ran)
		}
	}
	screen := l.types("5", l.key, "", "1", "")
	if strings.Join(l.rescued, "") != "admin" || strings.Join(l.ran, "|") != "stop urbackupos-server.service|--no-block start urbackupos-server.service" || !strings.Contains(screen, l.answer.Password) {
		t.Fatal(l.ran, l.rescued, screen)
	}
	if _, after, _ := strings.Cut(screen, l.answer.Password); !strings.Contains(after, clear) {
		t.Fatal("password stays on the screen")
	}
}

func TestFailedRescueStartsTheServerAgain(t *testing.T) {
	l := newLab(t, true)
	l.answer = rescued{Administrators: []string{"olga"}}
	if screen := l.types("5", l.key, "otto", "1"); !strings.Contains(screen, "Known: olga") || !strings.Contains(strings.Join(l.ran, "|"), "--no-block start") {
		t.Fatal(screen, l.ran)
	}
	l.received = errors.New("exit 1")
	if screen := l.types("5", l.key, "", "1"); !strings.Contains(screen, "Nothing changed") || !strings.Contains(strings.Join(l.ran, "|"), "--no-block start") {
		t.Fatal(screen, l.ran)
	}
	l.fail = "stop"
	if l.types("5", l.key, "", "1"); len(l.rescued) != 0 || !strings.Contains(strings.Join(l.ran, "|"), "--no-block start") {
		t.Fatal(l.ran)
	}
	l.fail = ""
	if l.types("5", l.key, "--config", "1"); len(l.rescued) != 0 || len(l.ran) != 0 {
		t.Fatal("option as a name", l.rescued)
	}
}

func TestSetupAsksForOneOfSeveralAddresses(t *testing.T) {
	l := newLab(t, false)
	if screen := l.types(""); strings.Contains(screen, "recovery key") || strings.Contains(screen, "Choose the address") {
		t.Fatal(screen)
	}
	l.addrs = append(l.addrs, netip.MustParseAddr("10.0.0.7"), netip.MustParseAddr("8.8.8.8"))
	if l.types("5", "3"); len(l.ran) != 0 {
		t.Fatal("public address offered", l.ran)
	}
	l.types("5", "2")
	text, _ := os.ReadFile(l.m.files.setup)
	if string(text) != "UBOS_LISTEN=--listen-ip=10.0.0.7\n" || strings.Join(l.ran, "|") != "--no-block restart urbackupos-setup.service" {
		t.Fatal(string(text), l.ran)
	}
}

func TestScreenShowsAnUnfinishedOrLostSetup(t *testing.T) {
	l := newLab(t, true)
	if strings.Contains(l.types(""), "Setup in the browser") {
		t.Fatal("shown without reason")
	}
	if err := os.WriteFile(l.m.files.unconfirmed, []byte("1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if screen := l.types(""); !strings.Contains(screen, "Setup in the browser") || strings.Contains(screen, l.key) {
		t.Fatal(screen)
	}
	// The root-owned copy remembers that this device was set up before.
	l = newLab(t, false)
	if screen := l.types(""); !strings.Contains(screen, "CONFIGURATION MISSING") {
		t.Fatal(screen)
	}
	if err := os.Remove(l.m.files.recipient); err != nil {
		t.Fatal(err)
	}
	if screen := l.types(""); !strings.Contains(screen, "Not set up yet") {
		t.Fatal(screen)
	}
}

func TestScreenNamesAFullLog(t *testing.T) {
	l := newLab(t, true)
	if strings.Contains(l.types(""), "LOG FULL") {
		t.Fatal("shown without reason")
	}
	if err := os.WriteFile(l.m.files.full, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(l.types(""), "LOG FULL") {
		t.Fatal("reason hidden")
	}
}
