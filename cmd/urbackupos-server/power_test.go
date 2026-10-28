package main

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"runtime"
	"testing"
	"ur-backupos/internal/power"
	"ur-backupos/internal/state"
)

func TestPowerPreviewOnlyInspectsExplicitState(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("native state unsupported")
	}
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "state")
	s, err := state.Initialize(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	var out bytes.Buffer
	if err = run(ctx, []string{"power-preview", "--dir", dir, "--mode", "poweroff"}, &out); err != nil {
		t.Fatal(err)
	}
	var result power.Preview
	if json.Unmarshal(out.Bytes(), &result) != nil || !result.ReadOnly || result.CanExecute || result.Candidate || result.Mode != power.Poweroff {
		t.Fatal("preview issued an execution grant")
	}
	out.Reset()
	if err = run(ctx, []string{"power-preview", "--dir", dir}, &out); err != nil {
		t.Fatal(err)
	}
	if json.Unmarshal(out.Bytes(), &result) != nil || result.Mode != power.Disabled {
		t.Fatal("energy mode enabled by default")
	}
	for _, args := range [][]string{{"power-preview", "--dir", "relative"}, {"power-preview", "--dir", dir, "--mode", "hibernate"}, {"power-preview", "--dir", dir, "--execute"}, {"power-preview", "--dir", filepath.Join(t.TempDir(), "missing")}} {
		out.Reset()
		if err = run(ctx, args, &out); err == nil || out.Len() != 0 {
			t.Fatal("invalid preview produced success")
		}
	}
}
