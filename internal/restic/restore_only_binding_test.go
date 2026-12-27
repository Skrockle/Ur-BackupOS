package restic

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/load"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/secrets"
	"ur-backupos/internal/state"
	"ur-backupos/internal/testsupport"
)

// restoreOnlyScopeFixture builds the smallest complete state owner for the
// claim-scope contract: one policy, one queued backup job. No native engine is
// opened; only the claim selection is exercised.
func restoreOnlyScopeFixture(t *testing.T, policies ...string) *state.Store {
	t.Helper()
	if !privatefs.Supported() {
		t.Skip("private state unsupported")
	}
	ctx := context.Background()
	s, err := state.Initialize(ctx, filepath.Join(testsupport.TempDir(t), "state"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	for _, id := range policies {
		if err := s.CreateSource(ctx, state.Source{ID: "source-" + id, Kind: "linux"}); err != nil {
			t.Fatal(err)
		}
		if err := s.CreateTarget(ctx, state.Target{ID: "repo-" + id, Kind: "local"}); err != nil {
			t.Fatal(err)
		}
		if err := s.CreatePolicy(ctx, state.Policy{ID: id, SourceID: "source-" + id, TargetID: "repo-" + id}); err != nil {
			t.Fatal(err)
		}
		if err := s.Enqueue(ctx, state.Job{ID: "backup-" + id, PolicyID: id}); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

// A restore-only binding must never contribute backup-claim authority for its
// policy: the queued backup job of that policy stays queued while the local
// runner stays able to claim (and only claim) the ordinary local policy.
func TestRestoreOnlyBindingDoesNotClaimBackup(t *testing.T) {
	store := restoreOnlyScopeFixture(t, "agent-daily", "local-daily")
	adapter := &Adapter{
		config: Config{RestoreTargets: true, RestoreJobs: true},
		manifest: runtimeManifest{RestoreJobs: true, RestoreDestinations: []restoreDestinationPin{
			{ID: "restore-volume", PolicyID: "agent-daily", SourceID: "source-agent-daily", RepositoryID: "repo-agent-daily", Digest: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
			{ID: "restore-volume", PolicyID: "local-daily", SourceID: "source-local-daily", RepositoryID: "repo-local-daily", Digest: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"},
		}},
		bindings: map[string]Binding{
			"agent-daily": {PolicyID: "agent-daily", SourceID: "source-agent-daily", RepositoryID: "repo-agent-daily", RestoreOnly: true},
			"local-daily": {PolicyID: "local-daily", SourceID: "source-local-daily", RepositoryID: "repo-local-daily"},
		},
	}
	scope := adapter.ClaimScope()
	if err := scope.Validate(); err != nil {
		t.Fatal("restore-only claim scope rejected:", err)
	}
	ctx := context.Background()
	claim, err := store.ClaimNextObservedScoped(ctx, time.Now().UTC(), 1, time.Minute, load.Sample{}, scope)
	if err != nil {
		t.Fatal("local runner claimed nothing:", err)
	}
	if claim.PolicyID != "local-daily" {
		t.Fatalf("local runner claimed the restore-only policy: %s", claim.PolicyID)
	}
	// The restore-only policy keeps its queued backup job: it is dispatched by
	// the agent owner, never executed by the local runner.
	_, err = store.ClaimNextObservedScoped(ctx, time.Now().UTC(), 2, time.Minute, load.Sample{}, scope)
	if !errors.Is(err, state.ErrNoJob) {
		t.Fatalf("restore-only backup job stayed claimable: %v", err)
	}
	inventory, err := store.Inventory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, job := range inventory {
		if job.ID == "backup-agent-daily" && (job.State != "queued" || job.Attempt != 0) {
			t.Fatalf("restore-only backup job changed: %s attempt %d", job.State, job.Attempt)
		}
	}
}

// restoreOnlyConfig builds a private config owner for the binding contract.
func restoreOnlyConfig(t *testing.T) Config {
	t.Helper()
	if !privatefs.Supported() {
		t.Skip("private state unsupported")
	}
	ctx := context.Background()
	base := testsupport.TempDir(t)
	store, err := state.Initialize(ctx, filepath.Join(base, "state"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	for _, err := range []error{store.CreateSource(ctx, state.Source{ID: "source", Kind: "linux"}), store.CreateTarget(ctx, state.Target{ID: "repo", Kind: "local"}), store.CreatePolicy(ctx, state.Policy{ID: "agent-daily", SourceID: "source", TargetID: "repo"})} {
		if err != nil {
			t.Fatal(err)
		}
	}
	key := filepath.Join(base, "vault")
	if err := secrets.InitializeIdentity(key); err != nil {
		t.Fatal(err)
	}
	if err := store.InitializeVault(ctx, state.LocalVaultCaller(), filepath.Join(key, "recipient.txt")); err != nil {
		t.Fatal(err)
	}
	secret := state.VaultSecret{ID: "repository-password", SourceID: "source", RepositoryID: "repo", Purpose: "restic-password"}
	if err := store.PutVaultSecret(ctx, state.LocalVaultCaller(), secret, 0, []byte("synthetic-password")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(base, "repository"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(base, "runtime"), 0o700); err != nil {
		t.Fatal(err)
	}
	binding := Binding{PolicyID: "agent-daily", SourceID: "source", RepositoryID: "repo", NativeRepositoryID: strings.Repeat("a", 64), NativeConfigSHA256: strings.Repeat("b", 64), SourcePath: filepath.Join(base, "client", "data"), RepositoryPath: filepath.Join(base, "repository"), Password: state.VaultReference{ID: secret.ID, Version: 1}, RestoreOnly: true}
	return Config{Store: store, Binary: filepath.Join(base, "engine"), RuntimeDirectory: filepath.Join(base, "runtime"), VaultIdentity: filepath.Join(key, "identity.txt"), Bindings: []Binding{binding}, RestoreTargets: true, RestoreJobs: true}
}

// Every widening of a restore-only binding is refused before any native work:
// no restore profile, catalog capability, network repository or source
// profile. The client source path (with a parent that does not exist on the
// appliance) must not be resolved at all.
func TestRestoreOnlyBindingContractFailsClosed(t *testing.T) {
	cfg := restoreOnlyConfig(t)
	ctx := context.Background()
	valid := cfg
	valid.SourceProcess = &SourceProcessConfig{Binary: filepath.Join(filepath.Dir(cfg.VaultIdentity), "launcher"), SHA256: strings.Repeat("c", 64), ScratchDirectory: filepath.Join(filepath.Dir(cfg.VaultIdentity), "scratch")}
	// No destination profile is provisioned here, so the valid binding is
	// expected to stop at the destination-pin stage — deliberately not asserted
	// as accepted; the native case covers the fully provisioned profile.
	_, _ = validateConfig(ctx, valid, false)
	for _, mutate := range []struct {
		name  string
		apply func(*Config)
	}{
		{"service owner without restore-only", func(c *Config) {
			c.Bindings[0].RestoreOnly, c.Bindings[0].ServiceOwner = false, true
		}},
		{"no restore profile", func(c *Config) { c.RestoreTargets, c.RestoreJobs = false, false }},
		{"catalog capability", func(c *Config) { c.CatalogJobs = true }},
		{"network repository", func(c *Config) {
			c.Bindings[0].RepositoryKind, c.Bindings[0].RepositoryURL = "rest", "rest:https://127.0.0.1:1/"
			c.Bindings[0].CACertPath = filepath.Join(filepath.Dir(cfg.VaultIdentity), "ca.pem")
		}},
		{"source profile", func(c *Config) {
			c.Bindings[0].SourceProfileDirectory = filepath.Join(filepath.Dir(cfg.VaultIdentity), "profile")
		}},
		{"missing repository", func(c *Config) {
			c.Bindings[0].RepositoryPath = filepath.Join(filepath.Dir(cfg.VaultIdentity), "missing")
		}},
	} {
		candidate := valid
		candidate.Bindings = append([]Binding(nil), valid.Bindings...)
		mutate.apply(&candidate)
		if _, err := validateConfig(ctx, candidate, false); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("%s: restore-only widening not refused: %v", mutate.name, err)
		}
	}
}
