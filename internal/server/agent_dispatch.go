package server

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"time"

	"ur-backupos/internal/agentbinding"
	"ur-backupos/internal/agentwire"
	"ur-backupos/internal/buildinfo"
	"ur-backupos/internal/load"
	"ur-backupos/internal/secrets"
	"ur-backupos/internal/state"
)

// AgentDispatch is the explicit private server profile of the productive agent
// dispatch owner. It claims only backup executions of agent-registered policies
// from the shared store, binds them to the private agent identity, keeps the
// claim lease alive while the agent runs and never commits a job. New never
// provisions or migrates the registry; the bundle must exist already.
type AgentDispatch struct {
	RegistryDirectory    string `json:"registry_directory"`
	Workers              int    `json:"workers"`
	PollMillis           int64  `json:"poll_millis"`
	LeaseMillis          int64  `json:"lease_millis"`
	MaxRunMillis         int64  `json:"max_run_millis"`
	ReconcileQuietMillis int64  `json:"reconcile_quiet_millis"`
	// VaultIdentity enables the authenticated grant endpoint. Empty keeps
	// secret delivery off: offers are served, no repository secret leaves.
	VaultIdentity string `json:"vault_identity,omitempty"`
}

// Grant states of one held execution. A delivered grant is never repeated; a
// refused vault transaction leaves the execution grantable for its own agent.
const (
	grantOpen = iota
	grantInFlight
	grantDelivered
	grantRecalled
)

// agentDispatchRenewal is the in-memory record of one execution this owner
// claimed, bound and still holds. Only such a record can release a secret.
type agentDispatchRenewal struct {
	cancel context.CancelFunc
	claim  state.Claim
	grant  int
	// stopped shuts the execution out of its repository for good.
	stopped bool
	// closed does the same after the reported end; the claim stays renewed.
	closed bool
}

var errAgentGrant = errors.New("agent grant unavailable")

type agentDispatchService struct {
	mu       sync.Mutex
	store    *state.Store
	registry *agentbinding.Registry
	scope    state.ClaimScope
	policies map[string]agentbinding.Binding
	workers  int
	poll     time.Duration
	lease    time.Duration
	maxRun   time.Duration
	quiet    time.Duration
	now      func() time.Time
	ctx      context.Context
	cancel   context.CancelFunc
	done     chan struct{}
	err      error
	closed   bool
	renew    map[string]*agentDispatchRenewal
	renewing sync.WaitGroup
	// vaultIdentity is the controller vault key file; empty disables grants.
	vaultIdentity string
	// presence limits offers to agents that asked for work within this time;
	// zero offers to every registered agent.
	presence time.Duration
	// held names policies for which nothing may start or go on.
	held func(policy string) bool
	seen map[string]time.Time
	// versions holds the commit time each seen agent names, zero if it names
	// none. An unknown built time of this server compares nothing.
	versions map[string]time.Time
	built    time.Time
	// interrupts enables ending interrupted executions. It requires that the
	// repository gateway asks admit for every request.
	interrupts bool
	requests   map[string]int // running repository requests per execution
	// full names executions whose storage limit was reached. Lost with a
	// restart: then the next attempt meets the limit again.
	full map[string]bool
}

func validAgentDispatchLimits(c AgentDispatch) bool {
	if !filepath.IsAbs(c.RegistryDirectory) || filepath.Clean(c.RegistryDirectory) != c.RegistryDirectory {
		return false
	}
	return c.Workers >= 1 && c.Workers <= 8 &&
		c.PollMillis >= 100 && c.PollMillis <= int64(time.Hour/time.Millisecond) &&
		c.LeaseMillis >= 1000 && c.LeaseMillis <= 600000 &&
		c.MaxRunMillis >= 60000 && c.MaxRunMillis <= int64(7*24*time.Hour/time.Millisecond) &&
		(c.ReconcileQuietMillis == 0 || (c.ReconcileQuietMillis >= int64(time.Hour/time.Millisecond) && c.ReconcileQuietMillis <= int64(7*24*time.Hour/time.Millisecond))) &&
		(c.VaultIdentity == "" || (filepath.IsAbs(c.VaultIdentity) && filepath.Clean(c.VaultIdentity) == c.VaultIdentity))
}

func localJobRoots(c *LocalJobs) []string {
	if c == nil {
		return nil
	}
	roots := []string{c.RuntimeDirectory}
	if c.SourceProcess != nil {
		roots = append(roots, c.SourceProcess.ScratchDirectory)
	}
	for _, b := range c.Bindings {
		// A restore-only SourcePath names the client source inside the native
		// restore prefix; it is no appliance path and no worker root.
		if !b.RestoreOnly {
			roots = append(roots, b.SourcePath)
		}
		roots = append(roots, b.RepositoryPath, b.SourceProfileDirectory)
	}
	if c.S3 != nil {
		roots = append(roots, c.S3.RuntimeDirectory)
		for _, b := range c.S3.Bindings {
			roots = append(roots, b.SourcePath)
		}
	}
	return roots
}

// protectAgentDispatch keeps the private registration bundle outside every
// exposed trust file, the state directory and every local worker root.
func protectAgentDispatch(cfg Config, c AgentDispatch, store *state.Store) error {
	if store != nil {
		return protectAgentDispatchPaths(cfg, c, store.Directory())
	}
	return protectAgentDispatchPaths(cfg, c, cfg.StateDir)
}

func protectAgentDispatchPaths(cfg Config, c AgentDispatch, stateDirectory string) error {
	reject := errors.New("agent dispatch protection unavailable")
	root, err := filepath.EvalSymlinks(c.RegistryDirectory)
	if err != nil || root != c.RegistryDirectory {
		return reject
	}
	protected := []string{cfg.CertificateFile, cfg.KeyFile, cfg.ClientCAFile, cfg.AuditWitnessFile, stateDirectory}
	protected = append(protected, localJobRoots(cfg.LocalJobs)...)
	for _, p := range protected {
		if p == "" {
			continue
		}
		canonical, err := filepath.EvalSymlinks(p)
		if err != nil || pathContains(root, canonical) || pathContains(canonical, root) {
			return reject
		}
	}
	if c.VaultIdentity == "" {
		return nil
	}
	// The vault key is read by the controller only: it must not lie inside the
	// registry, the state directory, a trust file or any local worker root.
	key, err := filepath.EvalSymlinks(c.VaultIdentity)
	if err != nil || key != c.VaultIdentity {
		return reject
	}
	for _, p := range append(protected, c.RegistryDirectory) {
		if p == "" {
			continue
		}
		canonical, err := filepath.EvalSymlinks(p)
		if err != nil || pathContains(canonical, key) || pathContains(key, canonical) {
			return reject
		}
	}
	return nil
}

func newAgentDispatchService(store *state.Store, registry *agentbinding.Registry, workers int, poll, lease, maxRun, quiet time.Duration) (*agentDispatchService, error) {
	if store == nil || registry == nil || workers < 1 || workers > 8 || poll < 100*time.Millisecond || poll > time.Hour || lease < time.Second || lease > 10*time.Minute || maxRun < time.Minute || maxRun > 7*24*time.Hour || quiet < 0 || quiet > 7*24*time.Hour || (quiet > 0 && quiet < time.Hour) {
		return nil, errors.New("agent dispatch requires bounded private limits")
	}
	policies := map[string]agentbinding.Binding{}
	ids := registry.Policies()
	for _, id := range ids {
		binding, err := registry.LookupPolicy(id)
		if err != nil {
			return nil, errors.New("agent dispatch registration not unique")
		}
		policies[id] = binding
	}
	scope := state.ClaimScope{PolicyIDs: append([]string(nil), ids...), Kinds: []string{"backup"}}
	if err := scope.Validate(); err != nil {
		return nil, errors.New("agent dispatch registration not usable as a claim scope")
	}
	return &agentDispatchService{store: store, registry: registry, scope: scope, policies: policies, workers: workers, poll: poll, lease: lease, maxRun: maxRun, quiet: quiet, now: time.Now, built: buildinfo.Current("urbackupos-server").Time, renew: map[string]*agentDispatchRenewal{}}, nil
}

// validateAgentDispatchProfile refuses an unqualified profile before the
// controller state is opened or taken over: a refused start must not fence live
// executions for an operator mistake in the private configuration.
func validateAgentDispatchProfile(cfg Config) error {
	if cfg.AgentDispatch == nil {
		return nil
	}
	c := *cfg.AgentDispatch
	if !cfg.ManagedIdentities || !validAgentDispatchLimits(c) {
		return errors.New("agent dispatch requires active managed state and bounded private profile")
	}
	if err := protectAgentDispatchPaths(cfg, c, cfg.StateDir); err != nil {
		return err
	}
	if _, err := agentbinding.Open(c.RegistryDirectory); err != nil {
		return errors.New("provisioned agent dispatch registry unavailable")
	}
	if c.VaultIdentity != "" {
		if _, err := secrets.ReadIdentity(c.VaultIdentity); err != nil {
			return errors.New("agent dispatch vault identity unavailable")
		}
	}
	return nil
}

// newAgentDispatch is the private profile gate. It refuses before any claim when
// state, identity mode, the private registration or the disjointness with the
// local job owner is not qualified.
func newAgentDispatch(cfg Config, store *state.Store, recovery bool) (*agentDispatchService, error) {
	if cfg.AgentDispatch == nil {
		return nil, nil
	}
	c := *cfg.AgentDispatch
	if store == nil || !cfg.ManagedIdentities || recovery || !validAgentDispatchLimits(c) {
		return nil, errors.New("agent dispatch requires active managed state and bounded private profile")
	}
	if err := protectAgentDispatch(cfg, c, store); err != nil {
		return nil, err
	}
	registry, err := agentbinding.Open(c.RegistryDirectory)
	if err != nil {
		return nil, errors.New("provisioned agent dispatch registry unavailable")
	}
	return newAgentDispatchFrom(cfg, store, registry)
}

// newAgentDispatchFrom builds the owner for an already opened registration.
func newAgentDispatchFrom(cfg Config, store *state.Store, registry *agentbinding.Registry) (*agentDispatchService, error) {
	c := *cfg.AgentDispatch
	snapshot, err := store.Snapshot(context.Background())
	if err != nil {
		return nil, errors.New("agent dispatch requires a readable job state")
	}
	policies := map[string]state.Policy{}
	for _, policy := range snapshot.Policies {
		policies[policy.ID] = policy
	}
	local := map[string]bool{}
	for _, id := range localJobPolicies(cfg.LocalJobs) {
		local[id] = true
	}
	for _, id := range registry.Policies() {
		policy, known := policies[id]
		binding, err := registry.LookupPolicy(id)
		if !known || err != nil || binding.SourceID() != policy.SourceID || binding.RepositoryID() != policy.TargetID || local[id] {
			return nil, errors.New("agent dispatch registration does not match one exclusive stored policy")
		}
	}
	service, err := newAgentDispatchService(store, registry, c.Workers, time.Duration(c.PollMillis)*time.Millisecond, time.Duration(c.LeaseMillis)*time.Millisecond, time.Duration(c.MaxRunMillis)*time.Millisecond, time.Duration(c.ReconcileQuietMillis)*time.Millisecond)
	if err != nil {
		return nil, err
	}
	service.vaultIdentity = c.VaultIdentity
	return service, nil
}

// localJobPolicies lists the policies whose backups the local job owner may claim. A policy
// with two owners is refused instead of being executed twice.
func localJobPolicies(c *LocalJobs) []string {
	var ids []string
	if c == nil {
		return ids
	}
	for _, b := range c.Bindings {
		// Restore-only bindings are excluded from the local backup claim scope
		// (state.ClaimScope.RestoreOnly) and are therefore no second owner.
		if !b.RestoreOnly {
			ids = append(ids, b.PolicyID)
		}
	}
	if c.S3 != nil {
		for _, b := range c.S3.Bindings {
			ids = append(ids, b.PolicyID)
		}
	}
	return ids
}

func (s *agentDispatchService) run(ctx context.Context) error {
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

// pass claims in bounded order and never blocks on a single execution. Only
// backup executions of registered policies are candidates; the shared claim
// owner keeps pools, resource locks, admission and the recovery barrier in
// force. A corrupted state stops the owner instead of guessing.
func (s *agentDispatchService) pass(ctx context.Context) error {
	open := s.scope
	if s.held != nil {
		open.PolicyIDs = nil
		for _, id := range s.scope.PolicyIDs {
			if !s.held(id) {
				open.PolicyIDs = append(open.PolicyIDs, id)
			}
		}
		if len(open.PolicyIDs) == 0 {
			return nil
		}
	}
	scope := open
	if s.presence > 0 {
		s.recall(ctx, func(c state.Claim) bool { return !s.isPresent(c.PolicyID) })
		scope.PolicyIDs = nil
		for _, id := range open.PolicyIDs {
			if s.isPresent(id) {
				scope.PolicyIDs = append(scope.PolicyIDs, id)
			}
		}
		if s.interrupts {
			// Also for computers that are gone: their jobs must not stay open.
			all := open
			all.ReconcileOnly = true
			if err := s.claim(ctx, all, load.Sample{}); err != nil {
				return err
			}
		}
		if len(scope.PolicyIDs) == 0 {
			return nil
		}
	}
	sample := load.Sample{}
	if source := load.NewHostSource(); source != nil {
		if measured, err := source.Sample(ctx); err == nil {
			sample = measured
		}
	}
	return s.claim(ctx, scope, sample)
}

func (s *agentDispatchService) claim(ctx context.Context, scope state.ClaimScope, sample load.Sample) error {
	for n := 0; n < s.workers; n++ {
		at := s.now().UTC()
		claim, err := s.claimNext(ctx, at, sample, scope)
		if errors.Is(err, state.ErrNoJob) {
			return nil
		}
		if err != nil {
			return errors.New("agent dispatch state unavailable")
		}
		if claim.Reconciling {
			// A dead or unobserved execution is inspected only: it is never
			// bound again, never re-offered and never renewed by this owner.
			s.reconcile(ctx, claim)
			continue
		}
		s.dispatch(ctx, claim)
	}
	return nil
}

// claimNext waits longer for a busy state than one ordinary access, because its
// failure ends the owner. Half the lease stays for the claimed execution.
func (s *agentDispatchService) claimNext(ctx context.Context, at time.Time, sample load.Sample, scope state.ClaimScope) (state.Claim, error) {
	wait := max(min(s.lease/2, 30*time.Second), state.TransactionTime(ctx))
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	return s.store.ClaimNextObservedScoped(state.Patient(ctx), at, s.workers, s.lease, sample, scope)
}

// dispatch binds the freshly claimed execution to the registered agent. The
// identity comes from the private registration, never from a wire value.
func (s *agentDispatchService) dispatch(ctx context.Context, c state.Claim) {
	binding, ok := s.policies[c.PolicyID]
	if !ok || !binding.Valid() || binding.AgentID() == "" {
		s.release(ctx, c)
		return
	}
	if err := s.store.BindAgentDispatch(ctx, c, binding.AgentID(), s.now().UTC()); err != nil {
		// Identity, rights or registration no longer qualify: the execution is
		// handed back as provably unstarted instead of being executed unbounded.
		s.release(ctx, c)
		return
	}
	s.startRenewal(c)
}

// release ends an execution this owner minted and never dispatched. The owner
// held it exclusively from the claim on, so "not started" is its own proof; the
// shared resolve keeps identity, attempt and backoff.
func (s *agentDispatchService) release(ctx context.Context, c state.Claim) {
	persist, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_ = s.store.Resolve(persist, c, s.now().UTC(), state.Outcome{JobID: c.ID, ExecutionID: c.ExecutionID, Status: state.Absent, Quiescent: true, NotStarted: true})
}

// recallUnstarted returns every offer whose repository key was never released
// to the queue. Without that key the agent cannot have started. The grant is
// closed first, under the lock that a release takes as well.
func (s *agentDispatchService) recallUnstarted(ctx context.Context) {
	s.recall(ctx, func(state.Claim) bool { return true })
}

// present notes that an authenticated agent asked for work.
func (s *agentDispatchService) present(agentID string) {
	if s == nil || s.presence <= 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, b := range s.policies {
		if b.AgentID() == agentID {
			if s.seen == nil {
				s.seen = map[string]time.Time{}
			}
			s.seen[agentID] = s.now()
			return
		}
	}
}

// reported notes the version an authenticated agent names. It is shown only
// and decides nothing.
func (s *agentDispatchService) reported(agentID, userAgent string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, known := s.seen[agentID]; !known {
		return
	}
	if s.versions == nil {
		s.versions = map[string]time.Time{}
	}
	s.versions[agentID] = agentwire.AgentBuilt(userAgent)
}

// outdated reports whether the agent of a plan was seen since the start of the
// server and is older than the agent this release hands out.
func (s *agentDispatchService) outdated(policy string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	built, known := s.versions[s.policies[policy].AgentID()]
	return known && !s.built.IsZero() && built.Before(s.built)
}

func (s *agentDispatchService) isPresent(policy string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	b := s.policies[policy]
	at, ok := s.seen[b.AgentID()]
	return ok && s.now().Sub(at) < s.presence
}

func (s *agentDispatchService) recall(ctx context.Context, selected func(state.Claim) bool) {
	s.mu.Lock()
	var candidates []*agentDispatchRenewal
	for _, renewal := range s.renew {
		candidates = append(candidates, renewal)
	}
	s.mu.Unlock()
	chosen := map[*agentDispatchRenewal]bool{}
	for _, renewal := range candidates {
		chosen[renewal] = selected(renewal.claim)
	}
	s.mu.Lock()
	var open []*agentDispatchRenewal
	for _, renewal := range s.renew {
		if chosen[renewal] && renewal.grant == grantOpen {
			renewal.grant = grantRecalled
			open = append(open, renewal)
		}
	}
	s.mu.Unlock()
	for _, renewal := range open {
		renewal.cancel()
		c := renewal.claim
		// On an error the claim runs out with its lease and is reconciled.
		_ = s.store.DeferUnstarted(ctx, c, s.now().UTC(), state.Outcome{JobID: c.ID, ExecutionID: c.ExecutionID, Status: state.Absent, Quiescent: true, NotStarted: true})
	}
}

// reconcile handles a reconciling execution. Without the explicitly configured
// absence evidence the claim is only released back into the fence; a safe retry
// needs the guarded store transition, which re-reads the evidence atomically.
func (s *agentDispatchService) reconcile(ctx context.Context, c state.Claim) {
	if s.interrupts && s.settle(ctx, c) {
		return
	}
	at := s.now().UTC()
	if s.quiet > 0 {
		if err := s.store.ResolveAgentAbsence(ctx, c, at, s.quiet, state.Outcome{JobID: c.ID, ExecutionID: c.ExecutionID, Status: state.Absent, Quiescent: true}); err == nil {
			return
		}
	}
	persist, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_ = s.store.Resolve(persist, c, at, state.Outcome{JobID: c.ID, ExecutionID: c.ExecutionID, Status: state.Unknown})
}

// startRenewal keeps the claim lease alive while the agent runs. Renewal ends on
// claim loss, on shutdown and at the fixed run ceiling; after that the lease
// expires and the execution is fenced as reconciling.
func (s *agentDispatchService) startRenewal(c state.Claim) {
	s.mu.Lock()
	base := s.ctx
	if s.closed || base == nil || s.renew[c.ExecutionID] != nil {
		s.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(base)
	renewal := &agentDispatchRenewal{cancel: cancel, claim: c}
	s.renew[c.ExecutionID] = renewal
	s.renewing.Add(1)
	s.mu.Unlock()
	go func() {
		defer s.renewing.Done()
		defer func() {
			s.mu.Lock()
			if s.renew[c.ExecutionID] == renewal {
				delete(s.renew, c.ExecutionID)
			}
			s.mu.Unlock()
			cancel()
		}()
		deadline := s.now().Add(s.maxRun)
		ticker := time.NewTicker(s.lease / 3)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				at := s.now().UTC()
				if at.After(deadline) || s.interrupted(ctx, c) {
					return
				}
				if _, err := s.store.RenewClaim(ctx, c, at, s.lease); err != nil {
					return
				}
			}
		}
	}()
}

// grant releases the repository secret of one execution this owner holds to the
// authenticated agent. The request names only job and execution; claim, policy,
// recipient and vault reference come from the held record and the private
// registration. The shared vault transaction re-checks identity, rights, claim,
// dispatch row and observation phase and commits the audit before delivery.
// At most one envelope is delivered per execution.
func (s *agentDispatchService) grant(ctx context.Context, fingerprint string, request agentwire.GrantRequest) ([]byte, error) {
	if s == nil || s.vaultIdentity == "" {
		return nil, errAgentGrant
	}
	s.mu.Lock()
	renewal := s.renew[request.ExecutionID]
	if renewal != nil && s.held != nil && s.held(renewal.claim.PolicyID) {
		renewal = nil
	}
	if s.closed || renewal == nil || renewal.claim.ID != request.JobID || renewal.claim.ExecutionID != request.ExecutionID || renewal.grant != grantOpen {
		s.mu.Unlock()
		return nil, errAgentGrant
	}
	binding, ok := s.policies[renewal.claim.PolicyID]
	if !ok || !binding.Valid() {
		s.mu.Unlock()
		return nil, errAgentGrant
	}
	renewal.grant = grantInFlight
	claim := renewal.claim
	s.mu.Unlock()
	operation, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	sealed, err := s.store.SealAgentJobSecret(operation, claim, fingerprint, binding, s.vaultIdentity)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		if renewal.grant == grantInFlight {
			renewal.grant = grantOpen
		}
		return nil, errAgentGrant
	}
	// The audit is committed: the release counts as delivered even if the
	// response is lost, so a retry never produces a second release.
	renewal.grant = grantDelivered
	return sealed, nil
}

func (s *agentDispatchService) start(ctx context.Context) error {
	s.mu.Lock()
	if s.closed || s.cancel != nil {
		s.mu.Unlock()
		return errors.New("agent dispatch owner already used")
	}
	operation, cancel := context.WithCancel(ctx)
	s.ctx, s.cancel = operation, cancel
	s.done = make(chan struct{})
	done := s.done
	s.mu.Unlock()
	if err := s.pass(operation); err != nil {
		cancel()
		s.mu.Lock()
		s.err = err
		close(done)
		s.mu.Unlock()
		return err
	}
	go func() { err := s.run(operation); s.mu.Lock(); s.err = err; close(done); s.mu.Unlock() }()
	select {
	case <-done:
		return errors.New("agent dispatch owner stopped during startup")
	default:
		return nil
	}
}

func (s *agentDispatchService) Done() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.done
}

func (s *agentDispatchService) stopped() bool {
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

func (s *agentDispatchService) Close() error {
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
	s.mu.Lock()
	for _, renewal := range s.renew {
		renewal.cancel()
	}
	s.mu.Unlock()
	joined := make(chan struct{})
	go func() { s.renewing.Wait(); close(joined) }()
	if done != nil {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			return errors.New("agent dispatch shutdown unconfirmed; claims remain protected")
		}
	}
	select {
	case <-joined:
	case <-time.After(5 * time.Second):
		return errors.New("agent dispatch lease owner did not join")
	}
	return nil
}
