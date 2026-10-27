package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"ur-backupos/internal/secrets"
	"ur-backupos/internal/state"
)

func TestVaultCLIIncludesRecoveryWithoutPlaintextOutput(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("native state protection unqualified")
	}
	ctx := context.Background()
	base := t.TempDir()
	dir := filepath.Join(base, "state")
	s, err := state.Initialize(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.CreateSource(ctx, state.Source{ID: "nas", Kind: "qnap"}); err != nil {
		t.Fatal(err)
	}
	if err = s.CreateTarget(ctx, state.Target{ID: "repo", Kind: "local"}); err != nil {
		t.Fatal(err)
	}
	if err = s.CreatePolicy(ctx, state.Policy{ID: "daily", SourceID: "nas", TargetID: "repo"}); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	keys, recovery := filepath.Join(base, "keys"), filepath.Join(base, "recovery-key")
	nextKey := filepath.Join(base, "next-key")
	for _, path := range []string{keys, recovery, nextKey} {
		if err := secrets.InitializeIdentity(path); err != nil {
			t.Fatal(err)
		}
	}
	marker := []byte("synthetic-cli-vault-marker")
	valueFile := filepath.Join(base, "value")
	if err = os.WriteFile(valueFile, marker, 0600); err != nil {
		t.Fatal(err)
	}
	request, _ := json.Marshal(map[string]any{"id": "password", "source_id": "nas", "repository_id": "repo", "purpose": "restic-password", "expected_version": 0, "value_file": valueFile})
	requestFile := filepath.Join(base, "request.json")
	if err = os.WriteFile(requestFile, request, 0600); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(base, "archive")
	var output bytes.Buffer
	commands := [][]string{
		{"vault-init", "--dir", dir, "--recipient", filepath.Join(keys, "recipient.txt")},
		{"vault-put", "--dir", dir, "--request", requestFile},
		{"vault-list", "--dir", dir},
		{"vault-audit", "--dir", dir},
		{"vault-export", "--dir", dir, "--identity", filepath.Join(keys, "identity.txt"), "--recipient", filepath.Join(recovery, "recipient.txt"), "--stage", filepath.Join(base, "stage"), "--out", archive},
		{"vault-rekey", "--dir", dir, "--identity", filepath.Join(keys, "identity.txt"), "--recipient", filepath.Join(nextKey, "recipient.txt")},
		{"vault-restore", "--bundle", archive, "--identity", filepath.Join(recovery, "identity.txt"), "--state-out", filepath.Join(base, "restored"), "--key-out", filepath.Join(base, "restored-key")},
	}
	for _, args := range commands {
		if err := run(ctx, args, &output); err != nil {
			t.Fatal(args[0], err)
		}
	}
	if bytes.Contains(output.Bytes(), marker) || bytes.Contains(output.Bytes(), []byte("AGE-SECRET-KEY")) {
		t.Fatal("CLI exposed secret")
	}
	if !bytes.Contains(output.Bytes(), []byte(`"recovery_pending":true`)) {
		t.Fatal("missing recovery gate")
	}
	output.Reset()
	if err := run(ctx, commands[1], &output); err == nil || output.Len() != 0 {
		t.Fatal("stale version reported success")
	}
}
