package main

import (
	"bytes"
	"context"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestWitnessCommandValidationAndExclusiveInitialization(t *testing.T) {
	var out bytes.Buffer
	ctx := context.Background()
	if err := run(ctx, []string{"--version"}, &out); err != nil || !strings.Contains(out.String(), "urbackupos-witness") {
		t.Fatal("version", err)
	}
	out.Reset()
	for _, args := range [][]string{nil, {"serve"}, {"init", "--dir", "relative"}, {"serve", "--secret", "synthetic-marker"}} {
		err := run(ctx, args, &out)
		if err == nil || strings.Contains(err.Error(), "synthetic-marker") || out.Len() != 0 {
			t.Fatal("unsafe command validation")
		}
	}
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		return
	}
	dir := filepath.Join(t.TempDir(), "witness")
	args := []string{"init", "--dir", dir, "--instance", strings.Repeat("a", 32), "--writer-fingerprint", strings.Repeat("b", 64)}
	if err := run(ctx, args, &out); err != nil || !strings.Contains(out.String(), `"initialized":true`) {
		t.Fatal("initialization", err)
	}
	out.Reset()
	if err := run(ctx, args, &out); err == nil || out.Len() != 0 {
		t.Fatal("existing witness overwritten")
	}
}
