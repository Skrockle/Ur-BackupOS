package server

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
	"ur-backupos/internal/auditnet"
	"ur-backupos/internal/jobs"
	"ur-backupos/internal/privatefs"
	native "ur-backupos/internal/restic"
	"ur-backupos/internal/restorebinding"
	"ur-backupos/internal/restreceiver"
	"ur-backupos/internal/state"
)

// LocalJobs is private server configuration. Existing native runtime and source
// bundles must be provisioned explicitly; New never initializes or migrates them.
type LocalJobs struct {
	Binary           string                      `json:"binary"`
	RuntimeDirectory string                      `json:"runtime_directory"`
	VaultIdentity    string                      `json:"vault_identity"`
	Bindings         []native.Binding            `json:"bindings"`
	SourceProcess    *native.SourceProcessConfig `json:"source_process"`
	Workers          int                         `json:"workers"`
	OperationMillis  int64                       `json:"operation_millis"`
	LeaseMillis      int64                       `json:"lease_millis"`
	RecoveryMillis   int64                       `json:"recovery_millis"`
	Restores         *LocalRestores              `json:"restores,omitempty"`
	S3               *LocalS3Jobs                `json:"s3,omitempty"`
}

// LocalS3Jobs is the private S3 job section: a separate adapter behind the
// common router. It carries only S3 bindings — the managed source process
// path is not qualified for the S3 backend, so the S3 backups run from the
// appliance under the owner's authority.
type LocalS3Jobs struct {
	RuntimeDirectory string           `json:"runtime_directory"`
	Bindings         []native.Binding `json:"bindings"`
}

// validLocalS3Jobs enforces the S3 section contract: only S3 bindings without
// a source profile, an own runtime directory and policies disjoint from the
// local adapter's (the router requires disjoint policies).
func validLocalS3Jobs(s *LocalS3Jobs, local []native.Binding) bool {
	if s == nil {
		return true
	}
	if !filepath.IsAbs(s.RuntimeDirectory) || filepath.Clean(s.RuntimeDirectory) != s.RuntimeDirectory || len(s.Bindings) < 1 {
		return false
	}
	seen := map[string]bool{}
	for _, b := range local {
		seen[b.PolicyID] = true
	}
	for _, b := range s.Bindings {
		if b.RepositoryKind != "s3" || b.SourceProfileDirectory != "" || seen[b.PolicyID] {
			return false
		}
	}
	return true
}

type ownedJobAdapter interface {
	jobs.Adapter
	Close() error
	Done() <-chan struct{}
}

// routedJobAdapter closes every child owner and reports Done only after all
// of them joined: the router routes, the children own their native resources.
type routedJobAdapter struct {
	jobs.Adapter
	children []ownedJobAdapter
	done     chan struct{}
}

func newRoutedJobAdapter(router jobs.Adapter, children ...ownedJobAdapter) *routedJobAdapter {
	done := make(chan struct{})
	go func() {
		for _, child := range children {
			<-child.Done()
		}
		close(done)
	}()
	return &routedJobAdapter{Adapter: router, children: children, done: done}
}

func (a *routedJobAdapter) Close() error {
	var errs []error
	for _, child := range a.children {
		errs = append(errs, child.Close())
	}
	return errors.Join(errs...)
}

func (a *routedJobAdapter) Done() <-chan struct{} { return a.done }

type localJobService struct {
	mu                  sync.Mutex
	runner              *jobs.Runner
	adapter             ownedJobAdapter
	cancel              context.CancelFunc
	done                chan struct{}
	err                 error
	closed              bool
	restoreDestinations []restorebinding.Binding
	restoreAutomatic    bool
	restoreLiteralV2    bool
	catalogEnabled      bool
}

func validLocalJobLimits(c LocalJobs) bool {
	return c.SourceProcess != nil && c.Workers >= 1 && c.Workers <= 8 && c.OperationMillis >= 1 && c.OperationMillis <= int64(7*24*time.Hour/time.Millisecond) && (c.LeaseMillis == 0 || (c.LeaseMillis >= 1000 && c.LeaseMillis <= 600000)) && (c.RecoveryMillis == 0 || (c.RecoveryMillis >= 1 && c.RecoveryMillis <= 300000))
}
func protectLocalJobs(cfg Config, c LocalJobs, witness *auditnet.Client, receiver *restreceiver.Receiver) error {
	return protectLocalJobsFor(cfg, c, witness, receiver, false)
}

// protectLocalJobsFor is protectLocalJobs; with initialize the native runtime
// and scratch directories may still be absent (under an unchanged trusted
// parent), because the explicit runtime initialization is what creates them.
func protectLocalJobsFor(cfg Config, c LocalJobs, witness *auditnet.Client, receiver *restreceiver.Receiver, initialize bool) error {
	reject := errors.New("local job protection unavailable")
	protected := []string{cfg.CertificateFile, cfg.KeyFile, cfg.ClientCAFile}
	if cfg.AuditWitnessFile != "" {
		protected = append(protected, cfg.AuditWitnessFile)
	}
	// The S3 CA is a trust anchor: it stays outside every worker root.
	for _, b := range c.Bindings {
		if b.CACertPath != "" {
			protected = append(protected, b.CACertPath)
		}
	}
	if c.S3 != nil {
		for _, b := range c.S3.Bindings {
			if b.CACertPath != "" {
				protected = append(protected, b.CACertPath)
			}
		}
	}
	if witness != nil {
		protected = append(protected, witness.TrustFiles()...)
	}
	if c.Restores != nil {
		for _, destination := range c.Restores.Destinations {
			protected = append(protected, destination.Registry)
		}
	}
	type workerRoot struct {
		path          string
		missingSource bool
	}
	roots := []workerRoot{{c.RuntimeDirectory, initialize}, {c.SourceProcess.ScratchDirectory, initialize}}
	for _, b := range c.Bindings {
		if b.RestoreOnly {
			// The native restore prefix names the client source; it is not an
			// appliance path and must neither be resolved nor required here.
			continue
		}
		roots = append(roots, workerRoot{b.SourcePath, c.Restores != nil})
		// Network bindings carry no local repository path and no source
		// profile; only the local model contributes those roots.
		if b.RepositoryPath != "" {
			roots = append(roots, workerRoot{b.RepositoryPath, false})
		}
		if b.SourceProfileDirectory != "" {
			roots = append(roots, workerRoot{b.SourceProfileDirectory, false})
		}
	}
	if c.S3 != nil {
		roots = append(roots, workerRoot{c.S3.RuntimeDirectory, false})
		for _, b := range c.S3.Bindings {
			roots = append(roots, workerRoot{b.SourcePath, false})
		}
	}
	for _, entry := range roots {
		root := entry.path
		canonical, err := filepath.EvalSymlinks(root)
		if os.IsNotExist(err) && entry.missingSource {
			// A missing original source is not a replacement source grant. Only
			// the absent leaf under an unchanged trusted parent is admissible;
			// dangling links and missing/aliased ancestors still fail closed.
			if _, leafErr := os.Lstat(root); os.IsNotExist(leafErr) {
				canonical, err = privatefs.Destination(root)
			}
		}
		if err != nil || canonical != root {
			return reject
		}
		for _, p := range protected {
			path, err := filepath.EvalSymlinks(p)
			if err != nil || pathContains(root, path) || pathContains(path, root) {
				return reject
			}
		}
		if receiver != nil {
			profile := receiver.Configuration()
			for _, p := range []string{profile.DataDirectory, profile.RuntimeDirectory} {
				if pathContains(root, p) || pathContains(p, root) {
					return reject
				}
			}
		}
	}
	return nil
}

// localJobsNativeConfig validates the private local job section and builds the
// native configuration. The server start and the explicit runtime
// initialization share it, so both describe exactly the same runtime manifest.
func localJobsNativeConfig(cfg Config, store *state.Store, witness *auditnet.Client, receiver *restreceiver.Receiver, recovery, initialize bool) (native.Config, error) {
	c := *cfg.LocalJobs
	if store == nil || !cfg.ManagedIdentities || recovery || !validLocalJobLimits(c) || !validLocalS3Jobs(c.S3, c.Bindings) {
		return native.Config{}, errors.New("local jobs require active managed state and bounded source profile")
	}
	if err := protectLocalJobsFor(cfg, c, witness, receiver, initialize); err != nil {
		return native.Config{}, err
	}
	nativeConfig := native.Config{Store: store, Binary: c.Binary, RuntimeDirectory: c.RuntimeDirectory, VaultIdentity: c.VaultIdentity, Bindings: c.Bindings, SourceProcess: c.SourceProcess}
	if err := configureLocalRestores(cfg, c, witness, receiver, &nativeConfig); err != nil {
		return native.Config{}, err
	}
	return nativeConfig, nil
}

// InitializeLocalJobs creates the native runtime (and the source scratch
// directory) of the configured local job section once. The server must be
// stopped (exclusive state access). Both directories must not exist yet and
// existing runtimes are never changed. The S3 section is not covered.
func InitializeLocalJobs(ctx context.Context, cfg Config) error {
	if cfg.LocalJobs == nil || cfg.LocalJobs.S3 != nil {
		return errors.New("local job runtime initialization requires a local job section without S3")
	}
	store, err := state.Open(ctx, cfg.StateDir)
	if err != nil {
		return errors.New("state unavailable")
	}
	defer store.Close()
	nativeConfig, err := localJobsNativeConfig(cfg, store, nil, nil, false, true)
	if err != nil {
		return err
	}
	adapter, err := native.Initialize(ctx, nativeConfig)
	if err != nil {
		return errors.New("local job runtime initialization failed (directories must not exist yet)")
	}
	return adapter.Close()
}

func newLocalJobs(cfg Config, store *state.Store, witness *auditnet.Client, receiver *restreceiver.Receiver, recovery bool) (*localJobService, error) {
	if cfg.LocalJobs == nil {
		return nil, nil
	}
	c := *cfg.LocalJobs
	nativeConfig, err := localJobsNativeConfig(cfg, store, witness, receiver, recovery, false)
	if err != nil {
		return nil, err
	}
	adapter, err := native.Open(context.Background(), nativeConfig)
	if err != nil {
		return nil, errors.New("provisioned local job runtime unavailable")
	}
	runnerAdapter := jobs.Adapter(adapter)
	owned := ownedJobAdapter(adapter)
	if c.S3 != nil {
		// The S3 section registers at the common router: one runner, disjoint
		// policies, each owner inventories its own native resources.
		s3Config := native.Config{Store: store, Binary: c.Binary, RuntimeDirectory: c.S3.RuntimeDirectory, VaultIdentity: c.VaultIdentity, Bindings: c.S3.Bindings}
		s3Adapter, err := native.Open(context.Background(), s3Config)
		if err != nil {
			adapter.Close()
			return nil, errors.New("provisioned local job runtime unavailable")
		}
		router, err := jobs.NewRouter(adapter, s3Adapter)
		if err != nil {
			adapter.Close()
			s3Adapter.Close()
			return nil, errors.New("provisioned local job runtime unavailable")
		}
		runnerAdapter = router
		owned = newRoutedJobAdapter(router, adapter, s3Adapter)
	}
	runner := &jobs.Runner{Store: store, Adapter: runnerAdapter, Workers: c.Workers, OperationTimeout: time.Duration(c.OperationMillis) * time.Millisecond, LeaseDuration: time.Duration(c.LeaseMillis) * time.Millisecond, RecoveryTimeout: time.Duration(c.RecoveryMillis) * time.Millisecond}
	return &localJobService{runner: runner, adapter: owned, restoreDestinations: append([]restorebinding.Binding(nil), nativeConfig.RestoreDestinations...), restoreAutomatic: nativeConfig.RestoreJobs, restoreLiteralV2: nativeConfig.RestoreLiteralV2, catalogEnabled: nativeConfig.CatalogJobs}, nil
}
func (s *localJobService) start(ctx context.Context) error {
	s.mu.Lock()
	if s.closed || s.cancel != nil {
		s.mu.Unlock()
		return errors.New("local job owner already used")
	}
	operation, cancel := context.WithCancel(ctx)
	s.cancel = cancel
	s.done = make(chan struct{})
	done := s.done
	s.runner.Ready()
	go func() { err := s.runner.Run(operation); s.mu.Lock(); s.err = err; close(done); s.mu.Unlock() }()
	s.mu.Unlock()
	select {
	case <-s.runner.Ready():
		select {
		case <-done:
			return fmt.Errorf("local job owner stopped during startup: %w", s.reason())
		default:
		}
		return ctx.Err()
	case <-done:
		return fmt.Errorf("local job inventory failed; server execution blocked: %w", s.reason())
	case <-ctx.Done():
		return ctx.Err()
	}
}

// reason is why the runner ended. Before Ready it always has one.
func (s *localJobService) reason() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err == nil {
		return jobs.ErrShutdown
	}
	return s.err
}
func (s *localJobService) Done() <-chan struct{} { s.mu.Lock(); defer s.mu.Unlock(); return s.done }
func (s *localJobService) stopped() bool {
	if s == nil {
		return true
	}
	select {
	case <-s.adapter.Done():
		return true
	default:
		return false
	}
}
func (s *localJobService) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	s.closed = true
	cancel, done := s.cancel, s.done
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			return jobs.ErrShutdown
		}
	}
	return s.adapter.Close()
}
