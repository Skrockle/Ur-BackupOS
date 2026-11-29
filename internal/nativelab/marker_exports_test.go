//go:build linux && amd64

package nativelab

import (
	"bytes"
	"context"
	"path/filepath"
	"testing"

	"ur-backupos/internal/secrets"
	"ur-backupos/internal/state"
	"ur-backupos/internal/testsupport"
)

// The general support exports of a marker-carrying controller state: the
// online state backup and the vault recovery export must carry the synthetic
// repository password only in encrypted form. Both exports run through the
// same library calls the urbackupos-server CLI uses (state-backup,
// vault-export), so no product path is duplicated here.
func TestMarkerfreieSupportexporte(t *testing.T) {
	password := markerPassword(t)
	markerControls(t, password)
	ctx := context.Background()
	root := testsupport.TempDir(t)
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	store, e := state.Initialize(ctx, filepath.Join(root, "controller"))
	must(e)
	t.Cleanup(func() { store.Close() })
	for _, e := range []error{
		store.CreateSource(ctx, state.Source{ID: "support-source", Kind: "linux"}),
		store.CreateTarget(ctx, state.Target{ID: "support-repo", Kind: "local"}),
		store.CreatePolicy(ctx, state.Policy{ID: "support-daily", SourceID: "support-source", TargetID: "support-repo"}),
	} {
		must(e)
	}
	keys := filepath.Join(root, "vault-keys")
	must(secrets.InitializeIdentity(keys))
	must(store.InitializeVault(ctx, state.LocalVaultCaller(), filepath.Join(keys, "recipient.txt")))
	must(store.PutVaultSecret(ctx, state.LocalVaultCaller(), state.VaultSecret{ID: "repository-password", SourceID: "support-source", RepositoryID: "support-repo", Purpose: "restic-password"}, 0, bytes.TrimSpace(password)))

	// Online state backup (state-backup): a verified online copy of the
	// controller SQLite (including the vault ciphertext), free of the
	// plaintext marker and non-trivial in size.
	backup := filepath.Join(root, "state-backup")
	must(store.Backup(ctx, backup))
	backupFiles, backupBytes := scanTreeForMarker(t, backup, password, 1)
	if backupBytes < 4096 {
		t.Fatalf("state backup is trivially small: %d bytes", backupBytes)
	}

	// Vault recovery export (vault-export): the age-encrypted bundle plus its
	// staging artifacts, free of the plaintext marker.
	stage, bundle := filepath.Join(root, "vault-stage"), filepath.Join(root, "vault-export")
	must(store.ExportVaultRecovery(ctx, state.LocalVaultCaller(), filepath.Join(keys, "identity.txt"), filepath.Join(keys, "recipient.txt"), stage, bundle))
	exportFiles, _ := scanTreeForMarker(t, bundle, password, 1)
	scanTreeForMarker(t, stage, password, 0)

	// The controller state itself: SQLite, vault ciphertext and audit stay
	// without the plaintext marker.
	stateFiles, stateBytes := scanTreeForMarker(t, filepath.Join(root, "controller"), password, 3)
	t.Logf("marker-free support exports: backup %d files, vault export %d files, controller %d files (%d bytes)", backupFiles, exportFiles, stateFiles, stateBytes)
}
