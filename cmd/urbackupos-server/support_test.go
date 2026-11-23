package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"

	"ur-backupos/internal/secrets"
	"ur-backupos/internal/state"
	"ur-backupos/internal/testsupport"
)

type supportBrokenWriter struct{}

func (supportBrokenWriter) Write([]byte) (int, error) {
	return 0, errors.New("synthetic writer failure")
}

func TestSupportSummaryExportsOnlyAllowlistedAuditAggregates(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("state platform unqualified")
	}
	ctx := context.Background()
	base := testsupport.TempDir(t)
	dir := filepath.Join(base, "synthetic-private-state")
	store, err := state.Initialize(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	keys := filepath.Join(base, "keys")
	if err := secrets.InitializeIdentity(keys); err != nil {
		t.Fatal(err)
	}
	owner := state.LocalVaultCaller()
	for _, err := range []error{
		store.CreateSource(ctx, state.Source{ID: "synthetic-private-source", Kind: "linux"}),
		store.CreateTarget(ctx, state.Target{ID: "synthetic-private-target", Kind: "local"}),
		store.InitializeVault(ctx, owner, filepath.Join(keys, "recipient.txt")),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := store.PutVaultSecret(ctx, owner, state.VaultSecret{ID: "synthetic-private-vault-id", SourceID: "synthetic-private-source", RepositoryID: "synthetic-private-target", Purpose: "restic-password"}, 0, []byte("synthetic-private-secret-marker")); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	args := []string{"support-summary", "--dir", dir}
	if err := run(ctx, args, &out); err == nil || out.Len() != 0 {
		t.Fatal("locked state yielded a summary")
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	db := filepath.Join(dir, "state.db")
	before, err := os.ReadFile(db)
	if err != nil {
		t.Fatal(err)
	}
	if err := run(ctx, args, &out); err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal("invalid support summary JSON")
	}
	want := map[string]any{"format": float64(1), "state_schema": float64(state.SchemaVersion), "vault_events_used": float64(2), "identity_events_used": float64(0), "audit_receipts_used": float64(0), "quota_alarm": false, "publication_pending": false, "witness_required": false}
	if !reflect.DeepEqual(got, want) || bytes.Contains(out.Bytes(), []byte("synthetic-private")) || bytes.Contains(out.Bytes(), []byte(dir)) {
		t.Fatal("summary breached its aggregate-only output contract")
	}
	after, err := os.ReadFile(db)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("inspection modified the state database")
	}
	if err := run(ctx, args, supportBrokenWriter{}); err == nil {
		t.Fatal("output failure reported success")
	}
	for _, invalid := range [][]string{{"support-summary", "--dir", filepath.Join(base, "missing")}, {"support-summary", "--dir", "relative"}, {"support-summary", "--dir", dir, "--raw"}} {
		out.Reset()
		if err := run(ctx, invalid, &out); err == nil || out.Len() != 0 {
			t.Fatal("invalid input yielded a summary")
		}
	}
}

func TestSupportSummaryRequiresOneExplicitTarget(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("state platform unqualified")
	}
	ctx := context.Background()
	base := testsupport.TempDir(t)
	dir := filepath.Join(base, "selected")
	other := filepath.Join(base, "different")
	for _, path := range []string{dir, other} {
		store, err := state.Initialize(ctx, path)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.Close(); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"--dir", dir}, {"--dir=" + dir}} {
		var out bytes.Buffer
		if err := run(ctx, append([]string{"support-summary"}, args...), &out); err != nil || !json.Valid(out.Bytes()) {
			t.Fatal("one explicit target did not yield JSON")
		}
	}
	for _, args := range [][]string{
		{"--dir", dir, "--dir=" + other},
		{"--dir=" + dir, "--dir", dir},
		{"--dir=", "--dir", dir},
		{"--dir", dir, "--dir=" + filepath.Join(base, "missing")},
	} {
		var out bytes.Buffer
		err := run(ctx, append([]string{"support-summary"}, args...), &out)
		if err == nil || err.Error() != "invalid support summary arguments" || out.Len() != 0 {
			t.Fatalf("repeated target did not fail during argument validation (error=%t, output=%t)", err != nil, out.Len() != 0)
		}
	}
}
