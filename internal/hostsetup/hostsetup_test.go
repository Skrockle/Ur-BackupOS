package hostsetup

import (
	"strings"
	"testing"
)

func TestSetupRefusesOptionsPathsAndLines(t *testing.T) {
	s, err := Normalize(Setup{Name: " Backup-01 ", Zone: "Europe/Berlin", Servers: []string{"192.168.1.1", "PTB.example", "192.168.1.1", "fd00::1"}})
	if err != nil || s.Name != "backup-01" || strings.Join(s.Servers, " ") != "192.168.1.1 ptb.example fd00::1" {
		t.Fatal(s, err)
	}
	if got := Sources(s); got != "server 192.168.1.1 iburst\nserver ptb.example iburst\nserver fd00::1 iburst\n" {
		t.Fatal(got)
	}
	if got := Sources(Default()); got != "pool 2.rocky.pool.ntp.org iburst\n" {
		t.Fatal(got)
	}
	for _, name := range []string{"", "-a", "a-", "a.b", "a b", "--static", "localhost", "123", strings.Repeat("a", 64)} {
		if _, err := Normalize(Setup{Name: name, Zone: "UTC"}); err == nil {
			t.Fatal("name", name)
		}
	}
	for _, zone := range []string{"", "Local", "../etc/passwd", "Europe/../UTC", "/UTC", "--help", "Europe/Nowhere", "UTC\n"} {
		if _, err := Normalize(Setup{Name: "a", Zone: zone}); err == nil {
			t.Fatal("zone", zone)
		}
	}
	for _, servers := range [][]string{{""}, {"a b"}, {"a\nallow all"}, {"-x"}, {"127.0.0.1"}, {"0.0.0.0"}, {"224.0.1.1"}, {"192.168.1"}, {"fe80::1%eth0"}, {"a", "b", "c", "d", "e"}} {
		if _, err := Normalize(Setup{Name: "a", Zone: "UTC", Servers: servers}); err == nil {
			t.Fatal("servers", servers)
		}
	}
}
