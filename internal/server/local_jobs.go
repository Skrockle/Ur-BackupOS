package server

import (
	"context"
	"errors"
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
}
type ownedJobAdapter interface {
	jobs.Adapter
	Close() error
	Done() <-chan struct{}
}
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
	reject := errors.New("local job protection unavailable")
	protected := []string{cfg.CertificateFile, cfg.KeyFile, cfg.ClientCAFile}
	if cfg.AuditWitnessFile != "" {
		protected = append(protected, cfg.AuditWitnessFile)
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
	roots := []workerRoot{{c.RuntimeDirectory, false}, {c.SourceProcess.ScratchDirectory, false}}
	for _, b := range c.Bindings {
		roots = append(roots, workerRoot{b.SourcePath, c.Restores != nil}, workerRoot{b.RepositoryPath, false}, workerRoot{b.SourceProfileDirectory, false})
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
func newLocalJobs(cfg Config, store *state.Store, witness *auditnet.Client, receiver *restreceiver.Receiver, recovery bool) (*localJobService, error) {
	if cfg.LocalJobs == nil {
		return nil, nil
	}
	c := *cfg.LocalJobs
	if store == nil || !cfg.ManagedIdentities || recovery || !validLocalJobLimits(c) {
		return nil, errors.New("local jobs require active managed state and bounded source profile")
	}
	if err := protectLocalJobs(cfg, c, witness, receiver); err != nil {
		return nil, err
	}
	nativeConfig := native.Config{Store: store, Binary: c.Binary, RuntimeDirectory: c.RuntimeDirectory, VaultIdentity: c.VaultIdentity, Bindings: c.Bindings, SourceProcess: c.SourceProcess}
	if err := configureLocalRestores(cfg, c, witness, receiver, &nativeConfig); err != nil {
		return nil, err
	}
	adapter, err := native.Open(context.Background(), nativeConfig)
	if err != nil {
		return nil, errors.New("provisioned local job runtime unavailable")
	}
	runner := &jobs.Runner{Store: store, Adapter: adapter, Workers: c.Workers, OperationTimeout: time.Duration(c.OperationMillis) * time.Millisecond, LeaseDuration: time.Duration(c.LeaseMillis) * time.Millisecond, RecoveryTimeout: time.Duration(c.RecoveryMillis) * time.Millisecond}
	return &localJobService{runner: runner, adapter: adapter, restoreDestinations: append([]restorebinding.Binding(nil), nativeConfig.RestoreDestinations...), restoreAutomatic: nativeConfig.RestoreJobs, restoreLiteralV2: nativeConfig.RestoreLiteralV2, catalogEnabled: nativeConfig.CatalogJobs}, nil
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
			return errors.New("local job owner stopped during startup")
		default:
		}
		return ctx.Err()
	case <-done:
		return errors.New("local job inventory failed; server execution blocked")
	case <-ctx.Done():
		return ctx.Err()
	}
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
