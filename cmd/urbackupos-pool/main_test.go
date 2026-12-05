package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type recorder struct{ calls []string }

func (r *recorder) Run(_ context.Context, _ []byte, name string, args ...string) ([]byte, error) {
	r.calls = append(r.calls, name+" "+strings.Join(args, " "))
	if name == "lsblk" {
		return []byte(`{"blockdevices":[]}`), nil
	}
	return nil, nil
}

func call(t *testing.T, dir, body string, r *recorder) (int, string) {
	t.Helper()
	rp, sp := filepath.Join(dir, "req.json"), filepath.Join(dir, "status.json")
	_ = os.WriteFile(rp, []byte(body), 0o600)
	code := run([]string{"handle", rp, sp, "rustfs.service", "/mnt/pool", filepath.Join(dir, "keys")}, r, &bytes.Buffer{})
	data, _ := os.ReadFile(sp)
	return code, string(data)
}

func TestRefusesWithoutPhraseOrWithUnknownFieldsAndRunsNothing(t *testing.T) {
	dir := t.TempDir()
	r := &recorder{}
	for name, body := range map[string]string{
		"no phrase":     `{"action":"reset","digest":"` + strings.Repeat("a", 64) + `","confirm":""}`,
		"wrong phrase":  `{"action":"reset","digest":"x","confirm":"pool loeschen"}`,
		"other action":  `{"action":"format","digest":"x","confirm":"POOL LOESCHEN"}`,
		"unknown field": `{"action":"reset","digest":"x","confirm":"POOL LOESCHEN","path":"/dev/vda"}`,
	} {
		if code, st := call(t, dir, body, r); code == 0 || !strings.Contains(st, `"failed"`) {
			t.Fatal("accepted", name, st)
		}
	}
	if len(r.calls) != 0 {
		t.Fatal("ran commands", r.calls)
	}
}

func TestMissingPoolFailsBeforeAnyChange(t *testing.T) {
	r := &recorder{}
	code, st := call(t, t.TempDir(), `{"action":"reset","digest":"x","confirm":"POOL LOESCHEN"}`, r)
	if code == 0 || !strings.Contains(st, `"failed"`) {
		t.Fatal(st)
	}
	for _, c := range r.calls {
		if !strings.HasPrefix(c, "lsblk") {
			t.Fatal("changed something", c)
		}
	}
}

func TestStatusWriteDoesNotFollowPlantedSymlinks(t *testing.T) {
	dir := t.TempDir()
	victim := filepath.Join(dir, "victim")
	_ = os.WriteFile(victim, []byte("keep"), 0o600)
	sp := filepath.Join(dir, "status.json")
	_ = os.Symlink(victim, sp)
	if err := writeStatus(sp, status{State: "failed"}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(victim); string(b) != "keep" {
		t.Fatal("followed a symlink")
	}
}
