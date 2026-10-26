package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
