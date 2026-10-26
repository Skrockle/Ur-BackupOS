package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"ur-backupos/internal/state"
)

func TestVersionAndInvalidArguments(t *testing.T) {
	var out bytes.Buffer
	if err := run(context.Background(), []string{"--version"}, &out); err != nil || !strings.Contains(out.String(), `"component":"urbackupos-server"`) {
		t.Fatalf("version: %s %v", out.String(), err)
	}
	for _, args := range [][]string{nil, {"serve"}, {"serve", "--config", "relative.json"}, {"serve", "--unknown"}, {"--version", "serve"}} {
		if err := run(context.Background(), args, &out); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
}

func TestStateCommandsRequireExplicitNewTargets(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("state platform unqualified")
	}
	ctx := context.Background()
	var output bytes.Buffer
	dir := filepath.Join(t.TempDir(), "state")
	if err := run(ctx, []string{"state-init", "--dir", dir}, &output); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), `"initialized":true`) {
		t.Fatal("missing init result")
	}
	if err := run(ctx, []string{"state-init", "--dir", dir}, &output); err == nil {
		t.Fatal("reinitialized existing state")
	}
	s, err := state.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.CreateSource(ctx, state.Source{ID: "test", Kind: "linux"}); err != nil {
		t.Fatal(err)
	}
	s.Close()
	dest := filepath.Join(t.TempDir(), "backup")
	if err := run(ctx, []string{"state-backup", "--dir", dir, "--out", dest}, &output); err != nil {
		t.Fatal(err)
	}
	restored, err := state.Open(ctx, dest)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	got, err := restored.Snapshot(ctx)
	if err != nil || len(got.Sources) != 1 {
		t.Fatal("CLI backup did not restore state", err)
	}
	for _, args := range [][]string{{"state-init", "--dir", "relative"}, {"state-backup", "--dir", dir}, {"state-backup", "--dir", dir, "--out", dest}} {
		if err := run(ctx, args, &output); err == nil {
			t.Fatalf("accepted invalid state command %v", args)
		}
	}
}

func TestInvalidConfigurationNeverStarts(t *testing.T) {
	dir := t.TempDir()
	for _, value := range []string{
		`{"listen":"127.0.0.1:0","listen":"127.0.0.1:1"}`,
		`{"listen":"127.0.0.1:0","extra":true}`,
		`{} {}`,
		strings.Repeat("x", (16<<10)+1),
	} {
		p := filepath.Join(dir, "config.json")
		if err := os.WriteFile(p, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
		if err := run(context.Background(), []string{"serve", "--config", p}, &bytes.Buffer{}); err == nil {
			t.Fatal("accepted invalid configuration")
		}
	}
}
