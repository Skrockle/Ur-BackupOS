package server

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	native "ur-backupos/internal/restic"
	"ur-backupos/internal/restorebinding"
	"ur-backupos/internal/state"
	"ur-backupos/internal/testsupport"
)

// agentRestoreOnlyFixture builds the private configuration of a server that
// owns a restore for a policy produced by the network agent: the original
// source lives on the client, so its absolute path is absent on the appliance
// (and its parent directory is not a private appliance directory either).
type agentRestoreOnlyFixture struct {
	cfg      Config
	jobs     LocalJobs
	binding  native.Binding
	registry string
	root     string
	store    *state.Store
}

func newAgentRestoreOnlyFixture(t *testing.T) agentRestoreOnlyFixture {
	t.Helper()
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("state platform unqualified")
	}
	base := testsupport.TempDir(t)
	dir := func(name string) string {
		p := filepath.Join(base, name)
		if err := os.Mkdir(p, 0o700); err != nil {
			t.Fatal(err)
		}
		return p
	}
	file := func(name string) string {
		p := filepath.Join(base, name)
		if err := os.WriteFile(p, []byte("synthetic"), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	store, err := state.Initialize(context.Background(), filepath.Join(base, "state"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	cfg := Config{CertificateFile: file("cert"), KeyFile: file("key"), ClientCAFile: file("ca")}
	root := dir("restore-parent")
	registry := filepath.Join(base, "restore-bindings")
	binding := native.Binding{
		PolicyID: "agent-daily", SourceID: "agent-source", RepositoryID: "agent-repo",
		// The client path: no such leaf and no such private parent locally.
		SourcePath:     "/nonexistent-agent-client/home/data",
		RepositoryPath: dir("repository"),
		RestoreOnly:    true,
	}
	// The registry is initialized independently of any local source path.
	if err := restorebinding.Initialize(registry, []restorebinding.Registration{{ID: "restore-volume", PolicyID: binding.PolicyID, SourceID: binding.SourceID, RepositoryID: binding.RepositoryID, Root: root}}, []string{cfg.CertificateFile}); err != nil {
		t.Fatal("restore destination registry:", err)
	}
	jobs := LocalJobs{
		Binary:           file("engine"),
		RuntimeDirectory: dir("runtime"),
		VaultIdentity:    file("identity"),
		Bindings:         []native.Binding{binding},
		SourceProcess:    &native.SourceProcessConfig{Binary: file("launcher"), SHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", ScratchDirectory: dir("scratch")},
		Restores:         &LocalRestores{Automatic: true, Destinations: []LocalRestoreDestination{{Registry: registry, DestinationID: "restore-volume", PolicyID: binding.PolicyID}}},
	}
	return agentRestoreOnlyFixture{cfg: cfg, jobs: jobs, binding: binding, registry: registry, root: root, store: store}
}

// A restore-only binding must not be turned into a local worker root: the
// agent path is not an appliance path and is neither resolved nor required.
func TestRestoreOnlyBindingIsNoLocalWorkerRoot(t *testing.T) {
	f := newAgentRestoreOnlyFixture(t)
	if err := protectLocalJobs(f.cfg, f.jobs, nil, nil); err != nil {
		t.Fatal("restore-only binding demanded a local source:", err)
	}
}

// The private restore profile references only immutable configuration and the
// agent repository; it must not require the client source path to exist.
func TestRestoreOnlyBindingOpensRestoreProfileWithoutLocalSource(t *testing.T) {
	f := newAgentRestoreOnlyFixture(t)
	// configureLocalRestores only reads the store directory for protection.
	out := native.Config{Store: f.store}
	if err := configureLocalRestores(f.cfg, f.jobs, nil, nil, &out); err != nil {
		t.Fatal("restore-only binding rejected by the restore profile:", err)
	}
	if !out.RestoreTargets || !out.RestoreJobs || len(out.RestoreDestinations) != 1 {
		t.Fatal("restore profile not published", out.RestoreTargets, out.RestoreJobs, len(out.RestoreDestinations))
	}
}

// A catalog capability for an agent-executed policy would turn a non-restore
// claim into local work; the private restore profile refuses it instead of
// publishing an unusable capability.
func TestRestoreOnlyBindingRejectsCatalogCapability(t *testing.T) {
	f := newAgentRestoreOnlyFixture(t)
	jobs := f.jobs
	restores := *jobs.Restores
	restores.Catalogs = true
	jobs.Restores = &restores
	out := native.Config{Store: f.store}
	if err := configureLocalRestores(f.cfg, jobs, nil, nil, &out); err == nil {
		t.Fatal("catalog capability for a restore-only policy accepted")
	}
}
