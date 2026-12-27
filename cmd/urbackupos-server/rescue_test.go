package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/state"
)

func TestRescueNeedsAStoppedServerAndReturnsThePassword(t *testing.T) {
	root, ctx := t.TempDir(), context.Background()
	dir := filepath.Join(root, "state")
	s, err := state.Initialize(ctx, dir)
	if err != nil {
		t.Skip("state platform unqualified")
	}
	if err = s.CreateConsoleAccount(ctx, access.Principal{ID: "admin", Role: access.Administrator}, "ein startpasswort", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	cfg, _ := json.Marshal(map[string]any{"managed_identities": true, "state_dir": dir, "clients": []any{map[string]string{"fingerprint_sha256": strings.Repeat("0", 64), "role": "status"}}})
	path := filepath.Join(root, "server.json")
	if err = os.WriteFile(path, cfg, 0o600); err != nil {
		t.Fatal(err)
	}
	rescue := func(id string) (string, error) {
		var out bytes.Buffer
		err := run(ctx, []string{"administrator-rescue", "--config", path, "--id", id}, &out)
		return out.String(), err
	}
	if out, err := rescue("admin"); err == nil || out != "" {
		t.Fatal("reset next to a running server", out)
	}
	s.Close()
	if out, err := rescue("otto"); err != nil || out != `{"administrators":["admin"]}`+"\n" {
		t.Fatal(out, err)
	}
	out, err := rescue("admin")
	var answer struct{ Password string }
	if err != nil || json.Unmarshal([]byte(out), &answer) != nil {
		t.Fatal(out, err)
	}
	if s, err = state.Open(ctx, dir); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if session, err := s.ConsoleLogin(ctx, "admin", answer.Password, "", time.Now()); err != nil || !session.NeedsFactor {
		t.Fatal("one-time password", err)
	}
}
