package agentprov

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ur-backupos/internal/agentbinding"
	"ur-backupos/internal/restorebinding"
	"ur-backupos/internal/state"
	"ur-backupos/internal/testsupport"
)

func fixture(t *testing.T) (Options, string) {
	t.Helper()
	root := testsupport.TempDir(t)
	ctx := context.Background()
	dir := filepath.Join(root, "state")
	st, err := state.Initialize(ctx, dir)
	if err != nil {
		t.Skip("native state unsupported:", err)
	}
	for _, e := range []error{st.CreateSource(ctx, state.Source{ID: "buildhost", Kind: "linux"}), st.CreateTarget(ctx, state.Target{ID: "local", Kind: "local"}), st.CreatePolicy(ctx, state.Policy{ID: "plan", SourceID: "buildhost", TargetID: "local"})} {
		if e != nil {
			t.Fatal(e)
		}
	}
	st.Close()
	src := filepath.Join(root, "source")
	if err := os.Mkdir(src, 0o700); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(src, "a.txt"), []byte("a"), 0o600)
	engine, launcher := filepath.Join(root, "engine"), filepath.Join(root, "launcher")
	os.WriteFile(engine, []byte("engine"), 0o500)
	os.WriteFile(launcher, []byte("launcher"), 0o500)
	var seen [][]byte
	run := func(_ context.Context, base string, args []string, password []byte) ([]byte, error) {
		seen = append(seen, append([]byte(nil), password...))
		repo := filepath.Join(base, "repo")
		if args[len(args)-1] == "check" {
			return nil, nil
		}
		if args[len(args)-2] == "cat" {
			return []byte(`{"id":"` + strings.Repeat("ab", 32) + `"}`), nil
		}
		if err := os.MkdirAll(repo, 0o700); err != nil {
			return nil, err
		}
		return nil, os.WriteFile(filepath.Join(repo, "config"), []byte("cfg"), 0o600)
	}
	return Options{StateDir: dir, Base: filepath.Join(root, "run"), Engine: engine, Launcher: launcher, SourceRoot: src, Exclude: []string{"cache"}, PolicyID: "plan", Controller: "https://192.0.2.1:9301", Run: run, SkipPin: true}, hex.EncodeToString([]byte("x"))
}

func TestProvisionBuildsRegistryProfileAndConfigsWithoutSecrets(t *testing.T) {
	o, _ := fixture(t)
	res, err := Provision(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	if res.AgentID != "agent-plan" || res.Instance == "" || len(res.NativeRepositoryID) != 64 || len(res.NativeConfigSHA256) != 64 {
		t.Fatalf("%+v", res)
	}
	for _, p := range []string{"registry", "source-profile", "keys-server/identity.txt", "keys-agent/recipient.txt", "provision.json", "agent-runtime/tmp", "restore-registry", "restore-target"} {
		if _, err := os.Stat(filepath.Join(o.Base, p)); err != nil {
			t.Fatal(p, err)
		}
	}
	raw, _ := os.ReadFile(filepath.Join(o.Base, "provision.json"))
	if strings.Contains(string(raw), "AGE-SECRET-KEY") || strings.Contains(string(raw), "password\":\"") {
		t.Fatal("secret in provision.json")
	}
	if _, err := restorebinding.Open(filepath.Join(o.Base, "restore-registry"), []string{o.Engine}); err != nil {
		t.Fatal("restore registry not openable:", err)
	}
	for _, p := range []string{"restore-runtime", "restore-scratch"} {
		if _, err := os.Stat(filepath.Join(o.Base, p)); err == nil {
			t.Fatal(p, "must be left to local-jobs-init")
		}
	}
	rc, _ := json.Marshal(res.RestoreConfig)
	if !strings.Contains(string(rc), `"restore_only":true`) || !strings.Contains(string(rc), `"automatic":true`) {
		t.Fatal("restore config incomplete:", string(rc))
	}
	if _, err := agentbinding.Open(filepath.Join(o.Base, "registry")); err != nil {
		t.Fatal("registry not openable:", err)
	}
	// A second base in the same state is refused with the real reason.
	second := o
	second.Base = o.Base + "-2"
	if _, err := Provision(context.Background(), second); err == nil || !strings.Contains(err.Error(), "vault") {
		t.Fatal("second vault not explained:", err)
	}
	// A second run never overwrites the first.
	if _, err := Provision(context.Background(), o); err == nil {
		t.Fatal("existing base overwritten")
	}
}

func TestProvisionRejectsUnknownPolicyAndWrongEngine(t *testing.T) {
	o, _ := fixture(t)
	bad := o
	bad.PolicyID = "missing"
	if _, err := Provision(context.Background(), bad); err == nil {
		t.Fatal("unknown policy accepted")
	}
	pin := o
	pin.SkipPin = false
	if _, err := Provision(context.Background(), pin); err == nil {
		t.Fatal("unpinned engine accepted")
	}
	if _, err := os.Stat(o.Base); err == nil {
		t.Fatal("base created for rejected input")
	}
}
