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

	"ur-backupos/internal/firewallprov"
)

type fakeRunner struct{ calls []string }

func (f *fakeRunner) Run(_ context.Context, _ []byte, name string, args ...string) ([]byte, error) {
	f.calls = append(f.calls, name+" "+strings.Join(args, " "))
	return nil, nil
}

func TestHandleAppliesTrialAndWritesStatus(t *testing.T) {
	dir := t.TempDir()
	pol := firewallprov.Policy{Port: 9301, Scope: firewallprov.ScopeNetworks, Networks: []string{"192.168.1.0/24"}}
	plan, _ := firewallprov.BuildPlan(pol)
	req, _ := json.Marshal(request{Action: "apply", Policy: pol, Digest: plan.Digest})
	rp, sp := filepath.Join(dir, "req.json"), filepath.Join(dir, "status.json")
	if err := os.WriteFile(rp, req, 0o600); err != nil {
		t.Fatal(err)
	}
	f := &fakeRunner{}
	if run([]string{"handle", rp, sp, filepath.Join(dir, "trial.json"), "9301"}, f, &bytes.Buffer{}) != 0 || len(f.calls) != 2 || !strings.Contains(f.calls[1], "--timeout=120") {
		t.Fatal("apply failed", f.calls)
	}
	data, _ := os.ReadFile(sp)
	if !strings.Contains(string(data), `"state":"trial"`) || !strings.Contains(string(data), "expires_at") {
		t.Fatal(string(data))
	}
}

func TestHandleRefusesBadInputWithoutRunningAnything(t *testing.T) {
	dir := t.TempDir()
	sp := filepath.Join(dir, "status.json")
	f := &fakeRunner{}
	for name, body := range map[string]string{
		"unknown field": `{"action":"apply","x":1}`,
		"bad digest":    `{"action":"apply","policy":{"port":9301,"scope":"anywhere"},"digest":"nope"}`,
		"bad action":    `{"action":"flush"}`,
		"low port":      `{"action":"apply","policy":{"port":22,"scope":"anywhere"},"digest":"x"}`,
	} {
		rp := filepath.Join(dir, "r.json")
		_ = os.WriteFile(rp, []byte(body), 0o600)
		if run([]string{"handle", rp, sp, filepath.Join(dir, "trial.json"), "9301"}, f, &bytes.Buffer{}) == 0 {
			t.Fatal("accepted", name)
		}
	}
	if len(f.calls) != 0 {
		t.Fatal("ran commands", f.calls)
	}
	link := filepath.Join(dir, "link.json")
	_ = os.Symlink(filepath.Join(dir, "r.json"), link)
	if run([]string{"handle", link, sp, filepath.Join(dir, "trial.json"), "9301"}, f, &bytes.Buffer{}) == 0 {
		t.Fatal("followed symlink")
	}
}

func TestConfirmNeedsRunningTrialAndPortIsFixed(t *testing.T) {
	dir := t.TempDir()
	pol := firewallprov.Policy{Port: 9301, Scope: firewallprov.ScopeNetworks, Networks: []string{"192.168.1.0/24"}}
	plan, _ := firewallprov.BuildPlan(pol)
	rp, sp, tp := filepath.Join(dir, "req.json"), filepath.Join(dir, "status.json"), filepath.Join(dir, "trial.json")
	send := func(action string, p firewallprov.Policy, digest, port string) int {
		body, _ := json.Marshal(request{Action: action, Policy: p, Digest: digest})
		_ = os.WriteFile(rp, body, 0o600)
		return run([]string{"handle", rp, sp, tp, port}, &fakeRunner{}, &bytes.Buffer{})
	}
	if send("confirm", pol, plan.Digest, "9301") == 0 {
		t.Fatal("confirmed without a trial")
	}
	if send("apply", pol, plan.Digest, "9302") == 0 {
		t.Fatal("accepted a port that is not the console port")
	}
	if send("apply", pol, plan.Digest, "9301") != 0 || send("confirm", pol, "other", "9301") == 0 {
		t.Fatal("trial flow or digest check")
	}
	if send("confirm", pol, plan.Digest, "9301") != 0 {
		t.Fatal("confirm after trial refused")
	}
	if _, err := os.Stat(tp); err == nil {
		t.Fatal("trial record kept after confirm")
	}
}

func TestStatusWriteDoesNotFollowPlantedSymlinks(t *testing.T) {
	dir := t.TempDir()
	victim := filepath.Join(dir, "victim")
	_ = os.WriteFile(victim, []byte("keep"), 0o600)
	sp := filepath.Join(dir, "status.json")
	_ = os.Symlink(victim, sp)
	if err := writeStatus(sp, status{State: "failed", At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(victim); string(b) != "keep" {
		t.Fatal("followed a symlink")
	}
	if info, err := os.Lstat(sp); err != nil || info.Mode()&os.ModeSymlink != 0 {
		t.Fatal("symlink not replaced")
	}
}
