//go:build linux && amd64

package nativelab

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	native "ur-backupos/internal/restic"
	"ur-backupos/internal/secrets"
	"ur-backupos/internal/state"
)

// newS3AdapterFixture constructs the private controller state the S3 backend
// adapter requires: a managed store with an s3 target, a vault with the
// per-source repository password and the opaque S3 credential references, and
// a private source directory. The S3 endpoint itself stays synthetic: this
// fixture proves the binding/manifest contract, not the network path.
func newS3AdapterFixture(t *testing.T, endpoint string) (native.Config, string) {
	t.Helper()
	l := newLab(t)
	ctx := context.Background()
	store, e := state.Initialize(ctx, filepath.Join(l.root, "controller"))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { store.Close() })
	for _, e := range []error{
		store.CreateSource(ctx, state.Source{ID: "s3-source", Kind: "linux"}),
		store.CreateTarget(ctx, state.Target{ID: "s3-repo", Kind: "s3"}),
		store.CreatePolicy(ctx, state.Policy{ID: "s3-daily", SourceID: "s3-source", TargetID: "s3-repo"}),
	} {
		if e != nil {
			t.Fatal(e)
		}
	}
	key := filepath.Join(l.root, "vault-key")
	if e = secrets.InitializeIdentity(key); e != nil {
		t.Fatal(e)
	}
	if e = store.InitializeVault(ctx, state.LocalVaultCaller(), filepath.Join(key, "recipient.txt")); e != nil {
		t.Fatal(e)
	}
	if e = store.PutVaultSecret(ctx, state.LocalVaultCaller(), state.VaultSecret{ID: "repository-password", SourceID: "s3-source", RepositoryID: "s3-repo", Purpose: "restic-password"}, 0, []byte("synthetic-repository-password")); e != nil {
		t.Fatal(e)
	}
	if e = store.PutVaultSecret(ctx, state.LocalVaultCaller(), state.VaultSecret{ID: "s3-access", SourceID: "s3-source", RepositoryID: "s3-repo", Purpose: "s3-access-key"}, 0, []byte("synthetic-s3-access-key")); e != nil {
		t.Fatal(e)
	}
	if e = store.PutVaultSecret(ctx, state.LocalVaultCaller(), state.VaultSecret{ID: "s3-secret", SourceID: "s3-source", RepositoryID: "s3-repo", Purpose: "s3-secret-key"}, 0, []byte("synthetic-s3-secret-key")); e != nil {
		t.Fatal(e)
	}
	caPath := filepath.Join(l.root, "lab-ca.pem")
	if e = os.WriteFile(caPath, []byte("synthetic-lab-certificate"), 0o600); e != nil {
		t.Fatal(e)
	}
	binding := native.Binding{
		PolicyID:           "s3-daily",
		SourceID:           "s3-source",
		RepositoryID:       "s3-repo",
		NativeRepositoryID: strings.Repeat("a", 64),
		NativeConfigSHA256: strings.Repeat("b", 64),
		SourcePath:         filepath.Join(l.root, "source"),
		RepositoryKind:     "s3",
		Endpoint:           endpoint,
		Bucket:             "s3-source-backups",
		Prefix:             "restic",
		CACertPath:         caPath,
		Password:           state.VaultReference{ID: "repository-password", Version: 1},
		S3AccessKey:        &state.VaultReference{ID: "s3-access", Version: 1},
		S3SecretKey:        &state.VaultReference{ID: "s3-secret", Version: 1},
	}
	cfg := native.Config{
		Store:            store,
		Binary:           l.bin,
		RuntimeDirectory: filepath.Join(l.root, "native-runtime"),
		VaultIdentity:    filepath.Join(key, "identity.txt"),
		Bindings:         []native.Binding{binding},
	}
	return cfg, caPath
}

// The S3 repository binding is part of the immutable runtime manifest: the
// adapter accepts it, reopening the same runtime directory with the identical
// manifest succeeds, and a manifest change (backend endpoint) without a new
// runtime binding fails with the exact immutable-binding error.
func TestS3BindingManifestwechselErfordertNeueRuntimeBindung(t *testing.T) {
	ctx := context.Background()
	cfg, _ := newS3AdapterFixture(t, "https://127.0.0.1:9110")
	adapter, e := native.Initialize(ctx, cfg)
	if e != nil {
		t.Fatal("adapter initialization", e)
	}
	if e = adapter.Close(); e != nil {
		t.Fatal("adapter close", e)
	}
	reopened, e := native.Open(ctx, cfg)
	if e != nil {
		t.Fatal("adapter reopen with identical manifest", e)
	}
	if e = reopened.Close(); e != nil {
		t.Fatal("adapter close", e)
	}
	changed := cfg
	changed.Bindings = append([]native.Binding(nil), cfg.Bindings...)
	changed.Bindings[0].Endpoint = "https://127.0.0.1:9111"
	if _, e = native.Open(ctx, changed); e == nil || e.Error() != "native runtime binding changed" {
		t.Fatalf("manifest change without a new runtime binding must fail with \"native runtime binding changed\", got %v", e)
	}
}
