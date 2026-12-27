package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/firewallprov"
	"ur-backupos/internal/strictjson"
)

type lab struct {
	t      *testing.T
	l      layout
	loaded []string
	fail   bool
}

func newLab(t *testing.T) *lab {
	return &lab{t: t, l: layout{spool: t.TempDir(), saved: filepath.Join(t.TempDir(), "firewall.json")}}
}

func (b *lab) load(rules []byte) error {
	if b.fail {
		return errors.New("exit 1")
	}
	b.loaded = append(b.loaded, string(rules))
	return nil
}

func (b *lab) run(mode, request string) (int, status) {
	b.t.Helper()
	if request != "" {
		if err := os.WriteFile(filepath.Join(b.l.spool, "request.json"), []byte(request), 0o600); err != nil {
			b.t.Fatal(err)
		}
	}
	code := run([]string{mode}, b.l, b.load, time.Now().UTC(), os.Stderr)
	data, err := os.ReadFile(filepath.Join(b.l.spool, "status.json"))
	var st status
	if err != nil || strictjson.Decode(data, &st) != nil {
		b.t.Fatal("no status", err)
	}
	return code, st
}

const office = `{"actor":"admin","client":"192.168.1.9","policy":{"web":{"all":false,"networks":["192.168.1.0/24"]},"agents":{"all":true}}}`

func TestPolicySurvivesARestart(t *testing.T) {
	b := newLab(t)
	if code, st := b.run("restore", ""); code != 0 || st.State != "default" || !st.Policy.Web.All || b.loaded[0] != string(firewallprov.Ruleset(firewallprov.Default())) {
		t.Fatal(code, st, b.loaded)
	}
	if code, st := b.run("handle", office); code != 0 || st.State != "saved" || st.Actor != "admin" || st.Policy.Web.All {
		t.Fatal(code, st)
	}
	if code, st := b.run("restore", ""); code != 0 || st.State != "saved" || st.Actor != "" || b.loaded[2] != b.loaded[1] || !strings.Contains(b.loaded[2], "192.168.1.0/24") {
		t.Fatal(code, st, b.loaded)
	}
	if err := os.WriteFile(b.l.saved, []byte(`{"web":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, st := b.run("restore", ""); code == 0 || st.State != "failed" || !st.Policy.Web.All || b.loaded[3] != b.loaded[0] {
		t.Fatal("broken setup must lead to the default rule", code, st)
	}
}

func TestRefusedRequestsChangeNothing(t *testing.T) {
	b := newLab(t)
	b.run("handle", office)
	for name, request := range map[string]string{
		"locks out":   strings.Replace(office, "192.168.1.9", "192.168.2.9", 1),
		"no client":   strings.Replace(office, "192.168.1.9", "", 1),
		"actor":       strings.Replace(office, `"admin"`, `"a b"`, 1),
		"free text":   strings.Replace(office, "192.168.1.0/24", "192.168.1.0/24 accept", 1),
		"extra field": strings.Replace(office, `"actor"`, `"port":22,"actor"`, 1),
	} {
		if code, st := b.run("handle", request); code == 0 || st.State != "failed" || st.Policy.Web.All || st.Policy.Web.Networks[0] != "192.168.1.0/24" || len(b.loaded) != 1 {
			t.Fatal(name, code, st)
		}
	}
	saved, _ := os.ReadFile(b.l.saved)
	b.fail = true
	if code, st := b.run("handle", strings.Replace(office, "192.168.1.0/24", "192.168.0.0/16", 1)); code == 0 || st.State != "failed" {
		t.Fatal(code, st)
	}
	if after, _ := os.ReadFile(b.l.saved); string(after) != string(saved) {
		t.Fatal("refused rules were saved")
	}
	b.fail, b.l.saved = false, filepath.Join(b.l.saved, "missing", "firewall.json")
	if code, _ := b.run("handle", office); code == 0 || b.loaded[len(b.loaded)-1] != string(firewallprov.Ruleset(firewallprov.Default())) {
		t.Fatal("unsaved rules stay active")
	}
	if run([]string{"handle", "x"}, b.l, b.load, time.Now(), os.Stderr) != 2 {
		t.Fatal("arguments")
	}
}

func TestResetOpensBothPortsAndKeepsTheOldSetup(t *testing.T) {
	b := newLab(t)
	b.run("handle", office)
	for range 2 {
		if code, st := b.run("reset", ""); code != 0 || st.State != "default" || st.Actor != "local-admin" || !st.Policy.Web.All || b.loaded[len(b.loaded)-1] != string(firewallprov.Ruleset(firewallprov.Default())) {
			t.Fatal(code, st)
		}
	}
	if _, saved, _ := readSaved(b.l.saved); saved {
		t.Fatal("setup still saved")
	}
	if p, saved, err := readSaved(b.l.saved + ".old"); err != nil || !saved || p.Web.All {
		t.Fatal("old setup lost", err)
	}
}
