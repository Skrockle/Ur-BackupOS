package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/strictjson"
)

type lab struct {
	t    *testing.T
	l    layout
	ran  []string
	fail string
}

func newLab(t *testing.T) *lab {
	return &lab{t: t, l: layout{spool: t.TempDir(), saved: filepath.Join(t.TempDir(), "host.json"), sources: filepath.Join(t.TempDir(), "ubos.sources")}}
}

func (b *lab) command(name string, args ...string) error {
	line := name + " " + strings.Join(args, " ")
	b.ran = append(b.ran, line)
	if b.fail != "" && strings.Contains(line, b.fail) {
		return errors.New("exit 1")
	}
	return nil
}

func (b *lab) run(mode, request string) (int, status) {
	b.t.Helper()
	if request != "" {
		if err := os.WriteFile(filepath.Join(b.l.spool, "request.json"), []byte(request), 0o600); err != nil {
			b.t.Fatal(err)
		}
	}
	b.ran = nil
	code := run([]string{mode}, b.l, b.command, time.Now().UTC(), os.Stderr)
	data, err := os.ReadFile(filepath.Join(b.l.spool, "status.json"))
	var st status
	if err != nil || strictjson.Decode(data, &st) != nil {
		b.t.Fatal("no status", err)
	}
	return code, st
}

func (b *lab) sources() string {
	data, _ := os.ReadFile(b.l.sources)
	return string(data)
}

const office = `{"actor":"admin","setup":{"name":"backup-01","zone":"Europe/Berlin","servers":["192.168.1.1"]}}`

func TestSetupSurvivesARestart(t *testing.T) {
	b := newLab(t)
	if code, st := b.run("restore", ""); code != 0 || st.State != "default" || !strings.HasPrefix(b.sources(), "pool ") {
		t.Fatal(code, st)
	}
	want := "hostnamectl --no-ask-password hostname backup-01|timedatectl --no-ask-password set-timezone Europe/Berlin"
	if code, st := b.run("handle", office); code != 0 || st.State != "saved" || st.Actor != "admin" || strings.Join(b.ran, "|") != want+"|systemctl start urbackupos-time-sources.service" || b.sources() != "server 192.168.1.1 iburst\n" {
		t.Fatal(code, st, b.ran, b.sources())
	}
	if err := os.Remove(b.l.sources); err != nil { // the other system slot
		t.Fatal(err)
	}
	if code, st := b.run("restore", ""); code != 0 || st.State != "saved" || st.Actor != "" || strings.Join(b.ran, "|") != want || b.sources() != "server 192.168.1.1 iburst\n" {
		t.Fatal(code, st, b.ran)
	}
	if err := os.WriteFile(b.l.saved, []byte(`{"name":"--x"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, st := b.run("restore", ""); code == 0 || st.State != "failed" || st.Setup.Name != "ubos-appliance" {
		t.Fatal(code, st)
	}
}

func TestRefusedAndFailedRequestsKeepTheSetup(t *testing.T) {
	b := newLab(t)
	b.run("handle", office)
	for name, request := range map[string]string{
		"actor":  strings.Replace(office, `"admin"`, `"a b"`, 1),
		"option": strings.Replace(office, "backup-01", "--static", 1),
		"line":   strings.Replace(office, "192.168.1.1", `x\nallow all`, 1),
		"field":  strings.Replace(office, `"actor"`, `"time":"now","actor"`, 1),
	} {
		if code, st := b.run("handle", request); code == 0 || st.State != "failed" || st.Setup.Name != "backup-01" || len(b.ran) != 0 {
			t.Fatal(name, code, st, b.ran)
		}
	}
	next := strings.NewReplacer("backup-01", "backup-02", "192.168.1.1", "192.168.1.2").Replace(office)
	for _, fail := range []string{"backup-02", "systemctl"} {
		b.fail = fail
		code, st := b.run("handle", next)
		if code == 0 || st.State != "failed" || st.Setup.Name != "backup-01" || b.sources() != "server 192.168.1.1 iburst\n" || !strings.Contains(strings.Join(b.ran, "|"), "hostname backup-01") {
			t.Fatal(fail, code, st, b.ran, b.sources())
		}
	}
	if run([]string{"handle", "x"}, b.l, b.command, time.Now(), os.Stderr) != 2 {
		t.Fatal("arguments")
	}
}
