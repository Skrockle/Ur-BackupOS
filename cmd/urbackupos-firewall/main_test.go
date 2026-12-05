package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
	if run([]string{"handle", rp, sp}, f, &bytes.Buffer{}) != 0 || len(f.calls) != 1 {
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
		if run([]string{"handle", rp, sp}, f, &bytes.Buffer{}) == 0 {
			t.Fatal("accepted", name)
		}
	}
	if len(f.calls) != 0 {
		t.Fatal("ran commands", f.calls)
	}
	link := filepath.Join(dir, "link.json")
	_ = os.Symlink(filepath.Join(dir, "r.json"), link)
	if run([]string{"handle", link, sp}, f, &bytes.Buffer{}) == 0 {
		t.Fatal("followed symlink")
	}
}
