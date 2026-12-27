package server

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"time"
	"ur-backupos/internal/auditnet"
	"ur-backupos/internal/jobs"
	native "ur-backupos/internal/restic"
	"ur-backupos/internal/state"
)

// AgentCompletionJobs is the explicit private server configuration for the
// independent agent job completion owner. Repository bindings and the bounded
// verification runtime must be provisioned explicitly; New never initializes or
// migrates them. The service owns no public endpoint, starts no backup and
// performs no work beyond its bounded reconciliation loop.
type AgentCompletionJobs struct {
	Binary           string           `json:"binary"`
	RuntimeDirectory string           `json:"runtime_directory"`
	VaultIdentity    string           `json:"vault_identity"`
	Bindings         []native.Binding `json:"bindings"`
	PollMillis       int64            `json:"poll_millis"`
	OperationMillis  int64            `json:"operation_millis"`
	LeaseMillis      int64            `json:"lease_millis"`
}

// agentCompletionVerifier is the read-only native verification entry point.
// It never imports an agent status report as an outcome.
type agentCompletionVerifier interface {
	VerifyCompletion(ctx context.Context, c state.Claim, closed bool) (native.VerifiedAgentManifest, error)
	Close() error
}

type agentCompletionService struct {
	mu                     sync.Mutex
	verifier               agentCompletionVerifier
	store                  *state.Store
	cancel                 context.CancelFunc
	done                   chan struct{}
	err                    error
	closed                 bool
	poll, operation, lease time.Duration
	// shutOut closes the repository to an execution and reports whether none
	// of its requests is running. Nil keeps an incomplete backup fenced.
	shutOut func(execution string) bool
	// closeAccess does the same but keeps the run renewed. Nil: no gate.
	closeAccess func(execution string) bool
	// held names policies whose executions may not be verified now.
	held func(policy string) bool
}

func validAgentCompletionLimits(c AgentCompletionJobs) bool {
	return len(c.Bindings) >= 1 && len(c.Bindings) <= 32 && c.PollMillis >= 100 && c.PollMillis <= int64(time.Hour/time.Millisecond) && c.OperationMillis >= 1 && c.OperationMillis <= int64(7*24*time.Hour/time.Millisecond) && c.LeaseMillis >= 1000 && c.LeaseMillis <= 600000
}

func protectAgentCompletion(cfg Config, c AgentCompletionJobs, store *state.Store, witness *auditnet.Client) error {
	reject := errors.New("agent completion protection unavailable")
	protected := []string{cfg.CertificateFile, cfg.KeyFile, cfg.ClientCAFile}
	if cfg.AuditWitnessFile != "" {
		protected = append(protected, cfg.AuditWitnessFile)
	}
	if store != nil {
		protected = append(protected, store.Directory())
	}
	if witness != nil {
		protected = append(protected, witness.TrustFiles()...)
	}
	roots := []string{c.RuntimeDirectory}
	for _, b := range c.Bindings {
		if b.RepositoryPath != "" {
			roots = append(roots, b.RepositoryPath)
		}
		if b.CACertPath != "" {
			protected = append(protected, b.CACertPath)
		}
	}
	for _, root := range roots {
		canonical, err := filepath.EvalSymlinks(root)
		if err != nil || canonical != root {
			return reject
		}
		for _, p := range protected {
			path, err := filepath.EvalSymlinks(p)
			if err != nil || pathContains(root, path) || pathContains(path, root) {
				return reject
			}
		}
	}
	return nil
}

func completionConfig(c AgentCompletionJobs, store *state.Store) native.Config {
	return native.Config{Store: store, Binary: c.Binary, RuntimeDirectory: c.RuntimeDirectory, VaultIdentity: c.VaultIdentity, Bindings: c.Bindings}
}

func newAgentCompletion(cfg Config, store *state.Store, witness *auditnet.Client, recovery bool) (*agentCompletionService, error) {
	if cfg.AgentCompletion == nil {
		return nil, nil
	}
	c := *cfg.AgentCompletion
	if store == nil || !cfg.ManagedIdentities || recovery || !validAgentCompletionLimits(c) {
		return nil, errors.New("agent completion requires active managed state and bounded profile")
	}
	if err := protectAgentCompletion(cfg, c, store, witness); err != nil {
		return nil, err
	}
	verifier, err := native.OpenAgentCompletion(context.Background(), completionConfig(c, store))
	if err != nil {
		return nil, errors.New("provisioned agent completion verification unavailable")
	}
	return &agentCompletionService{verifier: verifier, store: store, poll: time.Duration(c.PollMillis) * time.Millisecond, operation: time.Duration(c.OperationMillis) * time.Millisecond, lease: time.Duration(c.LeaseMillis) * time.Millisecond}, nil
}

// run enumerates held agent dispatches in bounded passes with monotonic
// per-execution deadlines. A corrupted or unavailable dispatch state fails
// closed: the owner stops instead of resolving from unclear evidence.
func (s *agentCompletionService) run(ctx context.Context) error {
	ticker := time.NewTicker(s.poll)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			if err := s.pass(ctx); err != nil {
				return err
			}
		}
	}
}

func (s *agentCompletionService) pass(ctx context.Context) error {
	candidates, err := s.store.AgentCompletionCandidates(ctx, time.Now().UTC())
	if err != nil {
		return errors.New("agent completion state unavailable")
	}
	for _, candidate := range candidates {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if s.held != nil && s.held(candidate.Claim.PolicyID) {
			continue
		}
		s.complete(ctx, candidate)
	}
	return nil
}

// complete resolves one execution only after independent read-only
// verification. Missing, unclear or contradictory evidence leaves the claim
// fenced: no resolve, no repeat flag and no deletion. Lease renewal never
// outlives the resolve.
func (s *agentCompletionService) complete(ctx context.Context, candidate state.AgentCompletionCandidate) {
	c := candidate.Claim
	operation, cancel := context.WithTimeout(ctx, s.operation)
	defer cancel()
	joinRenewal := s.renewWhile(operation, c, cancel)
	// Candidates reported their end: their computer needs no access any more.
	closed := s.closeAccess != nil && s.closeAccess(c.ExecutionID)
	verified, err := s.verifier.VerifyCompletion(operation, c, closed)
	joinRenewal()
	persist, cancelPersist := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancelPersist()
	if errors.Is(err, native.ErrNotCompleted) && s.shutOut != nil && s.shutOut(c.ExecutionID) {
		// Read completely and not the full backup: never a success, try again.
		_ = s.store.ResolveAgentInterrupted(persist, c, time.Now().UTC(), true, false)
		return
	}
	if err != nil {
		return
	}
	outcome := state.Outcome{JobID: c.ID, ExecutionID: c.ExecutionID, Status: state.Committed, Reference: verified.Data.SnapshotID, Quiescent: true}
	if verified.Data.Stats.Known() {
		outcome.Stats = &verified.Data.Stats
	}
	_ = s.store.ResolveAgentCompletion(persist, c, time.Now().UTC(), outcome, verified.Evidence())
}

// renewWhile shares the runner heartbeat pattern. A lost claim cancels the
// current verification; joining it before Resolve prevents a late renewal
// after completion.
func (s *agentCompletionService) renewWhile(ctx context.Context, c state.Claim, cancelOperation context.CancelFunc) func() {
	renewCtx, cancelRenew := context.WithCancel(ctx)
	stop := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		ticker := time.NewTicker(s.lease / 3)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				done <- nil
				return
			case <-renewCtx.Done():
				done <- nil
				return
			case <-ticker.C:
				if _, err := s.store.RenewClaim(renewCtx, c, time.Now().UTC(), s.lease); err != nil {
					select {
					case <-stop:
						done <- nil
						return
					default:
					}
					cancelOperation()
					done <- err
					return
				}
			}
		}
	}()
	return func() { close(stop); cancelRenew(); <-done }
}

func (s *agentCompletionService) start(ctx context.Context) error {
	s.mu.Lock()
	if s.closed || s.cancel != nil {
		s.mu.Unlock()
		return errors.New("agent completion owner already used")
	}
	operation, cancel := context.WithCancel(ctx)
	s.cancel = cancel
	s.done = make(chan struct{})
	done := s.done
	go func() { err := s.run(operation); s.mu.Lock(); s.err = err; close(done); s.mu.Unlock() }()
	s.mu.Unlock()
	select {
	case <-done:
		return errors.New("agent completion owner stopped during startup")
	default:
	}
	return nil
}

func (s *agentCompletionService) Done() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.done
}

// stopped reports whether the service loop has exited. Close joins the
// verifier synchronously afterwards.
func (s *agentCompletionService) stopped() bool {
	if s == nil {
		return true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.done == nil {
		return true
	}
	select {
	case <-s.done:
		return true
	default:
		return false
	}
}

func (s *agentCompletionService) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	s.closed = true
	cancel, done, verifier := s.cancel, s.done, s.verifier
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
	if verifier == nil {
		return nil
	}
	return verifier.Close()
}
