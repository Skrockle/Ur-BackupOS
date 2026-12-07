package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/state"
)

func TestConsoleAccountCommandsKeepPasswordOutOfOutput(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("state platform unqualified")
	}
	root := t.TempDir()
	ctx := context.Background()
	dir := filepath.Join(root, "state")
	s, err := state.Initialize(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	cfg, _ := json.Marshal(map[string]any{"managed_identities": true, "state_dir": dir, "clients": []any{map[string]string{"fingerprint_sha256": strings.Repeat("0", 64), "role": "status"}}})
	cfgFile := filepath.Join(root, "server.json")
	if err := os.WriteFile(cfgFile, cfg, 0600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { consoleInput = os.Stdin })
	const password = "correct horse battery"
	out := &bytes.Buffer{}
	consoleInput = strings.NewReader(password + "\n")
	if err := run(ctx, []string{"console-account-create", "--config", cfgFile, "--id", "ops", "--role", "administrator"}, out); err != nil {
		t.Fatal(err)
	}
	consoleInput = strings.NewReader(password + "\n")
	if err := run(ctx, []string{"console-account-create", "--config", cfgFile, "--id", "ops", "--role", "administrator"}, out); err == nil {
		t.Fatal("duplicate console account created")
	}
	consoleInput = strings.NewReader("")
	if err := run(ctx, []string{"console-account-reset", "--config", cfgFile, "--id", "ops"}, out); err == nil {
		t.Fatal("reset without password")
	}
	consoleInput = strings.NewReader("another long password\n")
	if err := run(ctx, []string{"console-account-reset", "--config", cfgFile, "--id", "ops"}, out); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "horse") || strings.Contains(out.String(), "another") || !strings.Contains(out.String(), `"id":"ops"`) {
		t.Fatal("unexpected console account output")
	}
	s, err = state.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.ConsoleLogin(ctx, "ops", password, "", time.Now()); err == nil {
		t.Fatal("old password still valid after reset")
	}
	if session, err := s.ConsoleLogin(ctx, "ops", "another long password", "", time.Now()); err != nil || !session.NeedsFactor {
		t.Fatal("reset account must log in and enroll a new factor", err)
	}
}
