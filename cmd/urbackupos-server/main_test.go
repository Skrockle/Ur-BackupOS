package main

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"ur-backupos/internal/state"
)

func TestExplicitMigrationCLI(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("state platform unqualified")
	}
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "legacy")
	s, err := state.Initialize(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	db, err := sql.Open("sqlite", filepath.Join(dir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("DROP TABLE restore_rejections"); err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{"DROP TABLE IF EXISTS appliance_setup", "DROP TABLE IF EXISTS console_recovery", "DROP TABLE IF EXISTS console_onetime", "DROP TABLE IF EXISTS identity_denial_groups", "DROP TABLE backup_stats", "DROP TABLE console_accounts", "DROP TABLE job_failures", "DROP TABLE restore_abandons", "DROP TABLE job_times", "DROP TABLE policy_selection", "DROP TABLE db_backups", "DROP TABLE retention_pins", "DROP TABLE catalog_requests", "DROP TABLE prune_requests", "DROP TABLE restore_requests", "DROP TABLE execution_admissions", "DROP TABLE agent_dispatches", "DROP TABLE pool_jobs", "DROP TABLE pool_runs", "DROP TABLE pool_members", "DROP TABLE job_pools", "DROP TABLE audit_receipts", "DROP TABLE audit_pending", "DROP TABLE audit_control", "DROP TABLE vault_events", "DROP TABLE vault_versions", "DROP TABLE vault_secrets", "DROP TABLE vault_config", "DROP TABLE identity_denials", "DROP TABLE identity_events", "DROP TABLE identity_invitations", "DROP TABLE identity_credentials", "DROP TABLE identity_repositories", "DROP TABLE identity_sources", "DROP TABLE identities", "DROP TABLE schedules", "DROP TABLE job_locks", "DROP TABLE job_runs", "PRAGMA user_version=1"} {
		if _, err = db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(t.TempDir(), "before")
	var out bytes.Buffer
	if err = run(ctx, []string{"state-migrate", "--dir", dir}, &out); err == nil {
		t.Fatal("missing backup accepted")
	}
	if out.Len() != 0 {
		t.Fatal("failure printed success")
	}
	if err = run(ctx, []string{"state-migrate", "--dir", dir, "--backup", backup}, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"migrated":true`) {
		t.Fatal("missing migration result")
	}
	if !strings.Contains(out.String(), `"schema":`+strconv.Itoa(state.SchemaVersion)) {
		t.Fatal("migration CLI reports a stale schema instead of current schema")
	}
	opened, err := state.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	opened.Close()
}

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
