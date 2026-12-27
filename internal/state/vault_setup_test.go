package state

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ur-backupos/internal/secrets"
	"ur-backupos/internal/testsupport"
)

func TestEnsureVaultResumesAndNeverReplacesAKey(t *testing.T) {
	ctx := context.Background()
	setup := func(t *testing.T) (*Store, string) {
		t.Helper()
		root := testsupport.TempDir(t)
		s, err := Initialize(ctx, filepath.Join(root, "state"))
		if err != nil {
			t.Skip("native state unsupported:", err)
		}
		t.Cleanup(func() { s.Close() })
		return s, filepath.Join(root, "vault-key")
	}
	read := func(t *testing.T, dir string) string {
		t.Helper()
		data, err := secrets.ReadIdentity(filepath.Join(dir, "identity.txt"))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	refused := func(t *testing.T, s *Store, dir, want string) {
		t.Helper()
		if err := s.EnsureVault(ctx, LocalVaultCaller(), dir); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("got %v, want %q", err, want)
		}
	}
	t.Run("new and repeated", func(t *testing.T) {
		s, dir := setup(t)
		for i := 0; i < 2; i++ {
			if err := s.EnsureVault(ctx, LocalVaultCaller(), dir); err != nil {
				t.Fatal(err)
			}
		}
		events, err := s.VaultAudit(ctx, LocalVaultCaller())
		if err != nil || events[0].Action != "vault.initialized" {
			t.Fatalf("audit %v %v", events, err)
		}
		n := 0
		for _, e := range events {
			if e.Action == "vault.initialized" {
				n++
			}
		}
		if n != 1 {
			t.Fatalf("vault initialized %d times", n)
		}
	})
	t.Run("interrupted while the key was written", func(t *testing.T) {
		s, dir := setup(t)
		if err := os.Mkdir(dir+".new", 0o700); err != nil {
			t.Fatal(err)
		}
		if err := s.EnsureVault(ctx, LocalVaultCaller(), dir); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("interrupted before the vault", func(t *testing.T) {
		s, dir := setup(t)
		if err := secrets.InitializeIdentity(dir); err != nil {
			t.Fatal(err)
		}
		before := read(t, dir)
		if err := s.EnsureVault(ctx, LocalVaultCaller(), dir); err != nil {
			t.Fatal(err)
		}
		if read(t, dir) != before {
			t.Fatal("existing key replaced")
		}
	})
	t.Run("lost key", func(t *testing.T) {
		s, dir := setup(t)
		if err := s.EnsureVault(ctx, LocalVaultCaller(), dir); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(dir, dir+"-away"); err != nil {
			t.Fatal(err)
		}
		refused(t, s, dir, "unavailable")
		if _, err := os.Lstat(dir); err == nil {
			t.Fatal("a new key was created for an existing vault")
		}
		if err := secrets.InitializeIdentity(dir); err != nil {
			t.Fatal(err)
		}
		refused(t, s, dir, "another key")
	})
	t.Run("incomplete key", func(t *testing.T) {
		s, dir := setup(t)
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		refused(t, s, dir, "incomplete")
	})
}
