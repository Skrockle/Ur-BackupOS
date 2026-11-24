package server

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/state"
	"ur-backupos/internal/testsupport"
)

func TestAgentCompletionProfileIsRefusedBeforeControllerStateTakeover(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("native state unavailable")
	}
	cfg, _, _, _ := fixture(t)
	cfg.StateDir = filepath.Join(testsupport.TempDir(t), "controller")
	ctx := context.Background()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	s, e := state.Initialize(ctx, cfg.StateDir)
	must(e)
	defer s.Close()
	must(s.CreateSource(ctx, state.Source{ID: "source", Kind: "linux"}))
	must(s.CreateTarget(ctx, state.Target{ID: "repo", Kind: "local"}))
	must(s.CreatePolicy(ctx, state.Policy{ID: "daily", SourceID: "source", TargetID: "repo"}))
	must(s.Enqueue(ctx, state.Job{ID: "pending", PolicyID: "daily"}))
	claim, e := s.ClaimNext(ctx, time.Now().UTC(), 1, time.Minute)
	must(e)
	must(s.Close())
	db := filepath.Join(cfg.StateDir, "state.db")
	before, e := os.ReadFile(db)
	must(e)
	unqualified := cfg
	unqualified.AgentCompletion = &AgentCompletionJobs{PollMillis: 1000, LeaseMillis: 1000, OperationMillis: 1000}
	result, e := New(unqualified)
	if result != nil {
		result.Close()
		t.Fatal("unqualified automatic completion profile opened")
	}
	after, readErr := os.ReadFile(db)
	must(readErr)
	if !bytes.Equal(before, after) {
		t.Fatal("refusing the completion profile changed SQLite state before rejection")
	}
	if e == nil || !strings.Contains(e.Error(), "independently verified completion evidence") {
		t.Fatal("profile did not explain the missing completion evidence")
	}
	observation, e := state.OpenInspection(ctx, cfg.StateDir)
	must(e)
	inv, e := observation.Inventory(ctx)
	must(e)
	if len(inv) != 1 || inv[0].State != "running" || inv[0].ExecutionID != claim.ExecutionID || inv[0].Reference != "" {
		t.Fatal("negative startup altered the pending job")
	}
	must(observation.Close())
	available, e := New(cfg)
	must(e)
	must(available.Close())
	observation, e = state.OpenInspection(ctx, cfg.StateDir)
	must(e)
	defer observation.Close()
	inv, e = observation.Inventory(ctx)
	must(e)
	if len(inv) != 1 || !inv[0].Reconciling || inv[0].ExecutionID != claim.ExecutionID {
		t.Fatal("normal controller did not apply existing takeover fence")
	}
}
