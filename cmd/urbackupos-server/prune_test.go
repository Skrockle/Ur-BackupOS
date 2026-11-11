package main

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"runtime"
	"testing"

	"ur-backupos/internal/secrets"
	"ur-backupos/internal/state"
)

// The prune-request CLI admits one queued prune job with its retention
// parameters; unknown policies and unsafe windows are rejected.
func TestPruneRequestCLI(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("state platform unqualified")
	}
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "state")
	s, err := state.Initialize(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range []error{
		s.CreateSource(ctx, state.Source{ID: "src-1", Kind: "linux"}),
		s.CreateTarget(ctx, state.Target{ID: "repo-1", Kind: "local"}),
		s.CreatePolicy(ctx, state.Policy{ID: "daily", SourceID: "src-1", TargetID: "repo-1"}),
	} {
		if e != nil {
			t.Fatal(e)
		}
	}
	keys := filepath.Join(t.TempDir(), "keys")
	if err = secrets.InitializeIdentity(keys); err != nil {
		t.Fatal(err)
	}
	if err = s.InitializeVault(ctx, state.LocalVaultCaller(), filepath.Join(keys, "recipient.txt")); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	if err = run(ctx, []string{"prune-request", "--dir", dir, "--policy", "daily", "--window", "24h", "--keep-last", "3"}, &out); err != nil {
		t.Fatal(err)
	}
	var response struct {
		JobID    string `json:"job_id"`
		PolicyID string `json:"policy_id"`
		Window   int64  `json:"window_seconds"`
		KeepLast int    `json:"keep_last"`
	}
	if json.Unmarshal(out.Bytes(), &response) != nil || len(response.JobID) != 32 || response.PolicyID != "daily" || response.Window != 86400 || response.KeepLast != 3 {
		t.Fatalf("prune request response wrong: %s", out.String())
	}
	reopened, err := state.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	inventory, err := reopened.Inventory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, c := range inventory {
		if c.ID == response.JobID {
			found = true
			if c.Kind != "prune" || c.State != "queued" {
				t.Fatalf("prune job state wrong: %+v", c)
			}
		}
	}
	if !found {
		t.Fatal("prune job not admitted")
	}
	if err = run(ctx, []string{"prune-request", "--dir", dir, "--policy", "unknown", "--window", "24h", "--keep-last", "3"}, &out); err == nil {
		t.Fatal("unknown policy accepted")
	}
	if err = run(ctx, []string{"prune-request", "--dir", dir, "--policy", "daily", "--window", "30s", "--keep-last", "3"}, &out); err == nil {
		t.Fatal("below-window accepted")
	}
	if err = run(ctx, []string{"prune-request", "--dir", dir, "--policy", "daily", "--window", "24h", "--keep-last", "-1"}, &out); err == nil {
		t.Fatal("negative keep-last accepted")
	}
}
