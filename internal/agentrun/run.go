// Package agentrun ties the existing bounded metadata observation, grant open
// and pinned native launcher start into one bounded agent run. The run is
// never a controller, vault, store or commit owner: status reports are
// unverifiable observations, job completion stays with the server-side
// completion owner and exit codes prove nothing. The library imports no
// controller, SQLite, vault or issuer package; the observation, poll and
// report ports are wired to the existing bounded agentclient transport by the
// program, and the launcher's CI-checked dependency boundary stays intact.
package agentrun

import (
	"context"
	"encoding/hex"
	"errors"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"ur-backupos/internal/agentgrant"
	"ur-backupos/internal/agentwire"
	"ur-backupos/internal/backuptags"
	"ur-backupos/internal/identifiers"
	"ur-backupos/internal/sourceexec"
)

// maxRemembered bounds the executions this process remembers as owned. A
// remembered execution is never repeated, so a controller re-offering a live
// dispatch cannot create a second snapshot for one execution identity.
const maxRemembered = 64

var (
	// ErrConfig rejects an incomplete or out-of-bounds run configuration.
	ErrConfig = errors.New("agent run configuration rejected")
	// ErrDeferred reports a transient condition before any secret or process
	// work: the next watchdog observation re-fetches instead of repeating a
	// lost grant inline.
	ErrDeferred = errors.New("agent execution deferred; re-observe operation")
	// ErrRefused reports a permanent refusal for this process. The execution
	// is never repeated; the server-side owner reconciles the unconfirmed run.
	ErrRefused = errors.New("agent execution refused; reconcile operation")
)

// Observation is one live dispatch observation. CurrentOffer copies only the
// most recently confirmed metadata binding with a live lease; Context is an
// additional stop gate, never permission to start a source helper or release
// a repository secret. Cancellation does not prove native process exit or
// backend completion.
type Observation interface {
	CurrentOffer() (agentwire.Offer, error)
	Context() context.Context
	Close()
}

// Execution joins one native launcher process group. Wait returns after the
// own group ended; its exit is never a backend receipt or unlock proof.
type Execution interface {
	Wait() error
}

// Launcher is the pinned native start port. Prepare derives the protected
// local source plan with a fresh private check; Start launches the pinned
// launcher as its own program with the fixed descriptor roles and takes
// ownership of both readers after the launcher started or failed. The port
// owns no claim, secret-release or commit authority.
type Launcher interface {
	Prepare(binding agentwire.Binding) (sourceexec.Plan, error)
	Start(ctx context.Context, plan sourceexec.Plan, password, control *os.File) (Execution, error)
	// StartManifest launches the launcher's separate manifest mode with the
	// same roles. It records the held source selection and backs up only that
	// manifest with the role tag; its exit is never a manifest receipt.
	StartManifest(ctx context.Context, plan sourceexec.Plan, password, control *os.File) (Execution, error)
}

// NativeLauncher is the pinned local start configuration: the qualified
// launcher program and engine, the protected source profile bundle and the
// private runtime with its cooperative guard. Paths and digests come from the
// protected local configuration, never from network data. Outside the
// qualified Linux/amd64 profile every start is refused; no fallback exists.
type NativeLauncher struct {
	LauncherPath   string
	LauncherSHA256 string
	EnginePath     string
	ProfileDir     string
	Protected      []string
	// Remote reaches a repository behind the appliance. RepositoryPath is then
	// an own private directory for the channel, and RemoteConfigSHA256 pins the
	// repository configuration the launcher checks before every run.
	Remote             func(execution string) http.Handler
	RemoteConfigSHA256 string
	RepositoryPath     string
	RuntimeDir         string
}

// Config owns the protected local agent run configuration. All ports and
// values come from the program's owner-only configuration, never from
// network data.
type Config struct {
	// Poll, Watch and Report share the existing bounded agent metadata
	// transport; the run owns no transport of its own.
	Poll   func(context.Context) ([]agentwire.Offer, error)
	Watch  func(context.Context, agentwire.Offer, time.Duration) (Observation, error)
	Report func(context.Context, agentwire.Offer, agentwire.Status) error
	// Grant supplies the sealed delivery envelope for one observed offer. It
	// is a protected local owner, not a network lookup by a client-supplied
	// reference; lost envelopes are re-fetched by the next observation.
	Grant    func(offer agentwire.Offer) ([]byte, error)
	Launcher Launcher
	AgentID  string
	// Identity is the protected local age identity of the bound grant
	// delivery; it is validated by the grant open and never logged.
	Identity string
	// Instance is the appliance instance ID of the protected local
	// configuration. It only attributes snapshots; the server-side completion
	// owner refuses any snapshot whose attribution differs.
	Instance           string
	Binding            agentwire.Binding
	NativeRepositoryID string
	NativeConfigSHA256 string
	MaximumMillis      int64
	WatchMaximum       time.Duration
	// Manifest runs the launcher's manifest mode before the data backup. It
	// stays an explicit opt-in until the server-side completion owner reads
	// manifest snapshots: today's inventory refuses their role tag.
	Manifest bool
}

// Runner performs bounded agent executions for one protected local binding.
type Runner struct {
	poll          func(context.Context) ([]agentwire.Offer, error)
	watch         func(context.Context, agentwire.Offer, time.Duration) (Observation, error)
	reportFn      func(context.Context, agentwire.Offer, agentwire.Status) error
	grant         func(agentwire.Offer) ([]byte, error)
	launcher      Launcher
	agentID       string
	identity      string
	instance      string
	binding       agentwire.Binding
	repositoryID  string
	configDigest  string
	maximumMillis int64
	watchMaximum  time.Duration
	manifest      bool
	reobserve     time.Duration
	mu            sync.Mutex
	seen          map[string]bool
	order         []string
	// unsent keeps terminal reports the controller did not take yet.
	unsent map[string]agentwire.Status
}

// New validates the complete protected local run configuration.
func New(cfg Config) (*Runner, error) {
	if cfg.Poll == nil || cfg.Watch == nil || cfg.Report == nil || cfg.Grant == nil || cfg.Launcher == nil {
		return nil, ErrConfig
	}
	if !identifiers.Valid(cfg.AgentID) || !cfg.Binding.Valid() || !backuptags.ValidRandom(cfg.Instance) {
		return nil, ErrConfig
	}
	if !digest64(cfg.NativeRepositoryID) || !digest64(cfg.NativeConfigSHA256) || cfg.Identity == "" || len(cfg.Identity) > 128 {
		return nil, ErrConfig
	}
	if cfg.MaximumMillis < 1 || cfg.MaximumMillis > int64(7*24*time.Hour/time.Millisecond) || cfg.WatchMaximum < time.Millisecond || cfg.WatchMaximum > 7*24*time.Hour {
		return nil, ErrConfig
	}
	return &Runner{
		poll:          cfg.Poll,
		watch:         cfg.Watch,
		reportFn:      cfg.Report,
		grant:         cfg.Grant,
		launcher:      cfg.Launcher,
		agentID:       cfg.AgentID,
		identity:      cfg.Identity,
		instance:      cfg.Instance,
		binding:       cfg.Binding,
		repositoryID:  cfg.NativeRepositoryID,
		configDigest:  cfg.NativeConfigSHA256,
		maximumMillis: cfg.MaximumMillis,
		watchMaximum:  cfg.WatchMaximum,
		manifest:      cfg.Manifest,
		reobserve:     5 * time.Second,
		seen:          map[string]bool{},
		unsent:        map[string]agentwire.Status{},
	}, nil
}

func digest64(value string) bool {
	data, e := hex.DecodeString(value)
	return e == nil && len(data) == 32 && hex.EncodeToString(data) == value
}

// Loop polls the bounded metadata transport and executes one bound offer at
// a time. Duplicate executions are never repeated by this process, foreign
// offers are refused before any observation and a deferred execution is
// re-observed by the next cycle. Transient transport failures skip one cycle.
func (r *Runner) Loop(ctx context.Context, pollInterval time.Duration) error {
	if pollInterval < time.Second || pollInterval > time.Hour {
		return ErrConfig
	}
	for {
		if e := ctx.Err(); e != nil {
			return e
		}
		offers, e := r.poll(ctx)
		if e == nil {
			for _, offer := range offers {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if r.remembered(offer.ExecutionID) {
					// The controller still waits for this run, but it is over.
					r.resend(ctx, offer)
					continue
				}
				if e := r.Execute(ctx, offer); e != nil && !errors.Is(e, ErrDeferred) && !errors.Is(e, ErrRefused) {
					return e
				}
			}
		}
		// Wait from the end of each cycle, including a slow transport failure.
		// A periodic tick can already be pending by then and trigger a burst.
		timer := time.NewTimer(pollInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

// Execute observes the existing dispatch, opens the bound grant and runs one
// pinned launcher execution with fixed status reporting. It performs no
// controller takeover, releases no secret outside the pipe handoff and never
// claims, unlocks or commits a job. The launcher exit is never interpreted.
func (r *Runner) Execute(ctx context.Context, offer agentwire.Offer) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if !r.expected(offer) {
		return ErrRefused
	}
	// Convert the wire wall-clock start deadline once to a local monotonic
	// deadline. A backwards clock correction cannot grant more start time.
	startDeadline := time.Time{}
	if !offer.StartBefore.IsZero() {
		startDeadline = time.Now().Add(time.Until(offer.StartBefore))
	}
	if !startDeadline.IsZero() && !time.Now().Before(startDeadline) {
		return ErrRefused
	}
	if !r.remember(offer.ExecutionID) {
		return ErrRefused
	}
	e := r.attempt(ctx, offer)
	if errors.Is(e, ErrDeferred) {
		// A deferred attempt owned no secret and started no launcher: the
		// next watchdog observation re-fetches instead of repeating the
		// grant inline.
		r.forget(offer.ExecutionID)
	}
	if errors.Is(e, ErrRefused) {
		// Never repeated by this process: say so instead of leaving the job
		// waiting for a run that does not exist.
		r.report(ctx, offer, phaseFailed, 2, errorCodeNativeFailure)
	}
	return e
}

// expected re-checks the observed offer against the protected local binding
// before any observation, grant or start work.
func (r *Runner) expected(offer agentwire.Offer) bool {
	if offer.ProtocolVersion != agentwire.OfferVersion || offer.Operation != "backup" || offer.SourceID != r.binding.SourceID || offer.RepositoryID != r.binding.RepositoryID || !time.Now().Before(offer.LeaseUntil) {
		return false
	}
	if !offer.StartBefore.IsZero() && (offer.StartBefore.Year() < 2000 || offer.StartBefore.Year() >= 2200) {
		return false
	}
	for _, id := range r.binding.PolicyIDs {
		if id == offer.PolicyID {
			return true
		}
	}
	return false
}

// open opens the one delivered grant against the observed offer. The controller
// may have renewed the lease in between: a grant with a later lease is opened
// only after the same execution was observed again with that lease.
func (r *Runner) open(watch Observation, sealed []byte, expected agentwire.Offer) ([]byte, agentwire.Offer, error) {
	limit := time.Now().Add(r.reobserve)
	for {
		password, e := agentgrant.Open(sealed, r.identity, expected, r.agentID, r.repositoryID, r.configDigest, time.Now().UTC())
		if e == nil {
			return password, expected, nil
		}
		for {
			if !time.Now().Before(limit) {
				return nil, expected, ErrRefused
			}
			select {
			case <-watch.Context().Done():
				return nil, expected, ErrRefused
			case <-time.After(50 * time.Millisecond):
			}
			current, e := watch.CurrentOffer()
			if e != nil || !agentwire.SameExecution(current, expected) {
				return nil, expected, ErrRefused
			}
			if current.LeaseUntil.After(expected.LeaseUntil) {
				expected = current
				break
			}
		}
	}
}

func (r *Runner) attempt(ctx context.Context, offer agentwire.Offer) error {
	watch, e := r.watch(ctx, offer, r.watchMaximum)
	if e != nil {
		return ErrDeferred
	}
	defer watch.Close()
	expected, e := watch.CurrentOffer()
	if e != nil {
		return ErrDeferred
	}
	if !agentwire.SameExecution(expected, offer) {
		return ErrRefused
	}
	plan, e := r.launcher.Prepare(r.binding)
	if e != nil {
		return ErrRefused
	}
	plan.Instance = r.instance
	plan.Offer = expected
	plan.StartBefore = expected.StartBefore
	plan.MaximumMillis = r.maximumMillis
	if !plan.Binding.Valid() || plan.Profile.PolicyID != expected.PolicyID || plan.Profile.SourceID != expected.SourceID || plan.Profile.RepositoryID != expected.RepositoryID {
		return ErrRefused
	}
	sealed, e := r.grant(expected)
	if e != nil {
		return ErrDeferred
	}
	password, expected, e := r.open(watch, sealed, expected)
	if e != nil {
		return ErrRefused
	}
	defer clear(password)
	plan.Offer = expected
	// Status reports are unverifiable observations. The first profile
	// invents no counters, no success phase and never state.Outcome; a lost
	// response is retried once as the identical repeat, which stays a 204 on
	// the controller. Scanning is reported once, after the first start.
	scanning := func() { r.report(ctx, expected, phaseScanning, 1, "") }
	if r.manifest {
		// The manifest run uses its own pipe with a copy of the one delivered
		// password; no second grant is fetched for the same execution.
		manifestPlan := plan
		manifestPlan.NativeRepositoryID = r.repositoryID
		copied := append([]byte(nil), password...)
		lost, waitErr, e := r.launch(ctx, watch, manifestPlan, copied, r.launcher.StartManifest, scanning)
		if e != nil {
			return ErrRefused
		}
		if lost || waitErr != nil {
			// Without a confirmed manifest run the data backup never starts:
			// a data point without its expectation could not be completed.
			r.finish(ctx, expected, lost, waitErr)
			return nil
		}
		lost, waitErr, e = r.launch(ctx, watch, plan, password, r.launcher.Start, nil)
		if e != nil {
			// The manifest point exists; the server-side owner reconciles.
			r.report(ctx, expected, phaseFailed, 2, errorCodeNativeFailure)
			return nil
		}
		r.finish(ctx, expected, lost, waitErr)
		return nil
	}
	lost, waitErr, e := r.launch(ctx, watch, plan, password, r.launcher.Start, scanning)
	if e != nil {
		return ErrRefused
	}
	r.finish(ctx, expected, lost, waitErr)
	return nil
}

// launch hands the password into a fresh pipe, starts one pinned launcher
// mode and feeds the plan and bounded heartbeats on the observation's stop
// gate until the own process group ended. lost reports a cut stop gate; the
// launcher exit is returned as an observation only.
func (r *Runner) launch(ctx context.Context, watch Observation, plan sourceexec.Plan, password []byte, start func(context.Context, sourceexec.Plan, *os.File, *os.File) (Execution, error), started func()) (bool, error, error) {
	reader, e := handoff(password)
	if e != nil {
		return false, nil, ErrRefused
	}
	control, writer, e := os.Pipe()
	if e != nil {
		reader.Close()
		return false, nil, ErrRefused
	}
	execution, e := start(ctx, plan, reader, control)
	if e != nil {
		control.Close()
		writer.Close()
		return false, nil, ErrRefused
	}
	// The feed writes the plan and bounded heartbeats on the observation's
	// stop gate: a dead watchdog closes the control end and ends the own
	// launcher without producing an unlock proof. The wrapper records a lost
	// watchdog re-fetch separately: FeedHeartbeats reports the normal
	// cancellation and a lost watchdog with the same error.
	feedCtx, cancelFeed := context.WithCancel(watch.Context())
	feedDone := make(chan error, 1)
	var watchdogLost atomic.Bool
	observed := watch.CurrentOffer
	go func() {
		feedDone <- sourceexec.Feed(feedCtx, writer, plan, func() (agentwire.Offer, error) {
			offer, e := observed()
			if e != nil {
				watchdogLost.Store(true)
			}
			return offer, e
		})
	}()
	if started != nil {
		started()
	}
	waitErr := execution.Wait()
	cancelFeed()
	<-feedDone
	return watchdogLost.Load() || watch.Context().Err() != nil, waitErr, nil
}

// finish reports the terminal observation of the last launcher run.
func (r *Runner) finish(ctx context.Context, offer agentwire.Offer, lost bool, waitErr error) {
	switch {
	case lost:
		// The stop gate was cut: no trustworthy process-group observation
		// remains, so the run reports reconciliation instead of an end.
		r.report(ctx, offer, phaseAwaiting, 2, "")
	case waitErr != nil:
		// A nonzero launcher end is a blocking observation, never success
		// authority; the independent completion owner stays the commit owner.
		r.report(ctx, offer, phaseFailed, 2, errorCodeNativeFailure)
	default:
		r.report(ctx, offer, phaseEnded, 2, "")
	}
}

const (
	phaseScanning          = "scanning"
	phaseEnded             = "ended"
	phaseFailed            = "failed"
	phaseAwaiting          = "awaiting_reconciliation"
	errorCodeNativeFailure = "native_failure"
)

// reportRetryDelay covers one lost controller response without inventing
// progress: the identical repeat stays a 204 on the controller.
const reportRetryDelay = time.Second

func (r *Runner) report(ctx context.Context, offer agentwire.Offer, phase string, sequence uint64, errorCode string) {
	status := agentwire.Status{ProtocolVersion: agentwire.Version, JobID: offer.JobID, ExecutionID: offer.ExecutionID, Sequence: sequence, Phase: phase, ErrorCode: errorCode}
	if r.reportFn(ctx, offer, status) == nil || ctx.Err() != nil {
		return
	}
	select {
	case <-ctx.Done():
	case <-time.After(reportRetryDelay):
		if r.reportFn(ctx, offer, status) == nil || phase == phaseScanning {
			return
		}
		r.mu.Lock()
		r.unsent[offer.ExecutionID] = status
		r.mu.Unlock()
	}
}

// resend repeats a terminal report that got lost, identical to the first one.
func (r *Runner) resend(ctx context.Context, offer agentwire.Offer) {
	r.mu.Lock()
	status, lost := r.unsent[offer.ExecutionID]
	r.mu.Unlock()
	if lost && r.reportFn(ctx, offer, status) == nil {
		r.mu.Lock()
		delete(r.unsent, offer.ExecutionID)
		r.mu.Unlock()
	}
}

// handoff writes the plaintext password into a fresh read pipe and wipes
// every buffer copy after the writer closes. The pipe is the only plaintext
// handoff; no secret value reaches arguments, environment, logs or reports.
func handoff(password []byte) (*os.File, error) {
	reader, writer, e := os.Pipe()
	if e != nil {
		clear(password)
		return nil, ErrRefused
	}
	if _, e = writer.Write(password); e != nil {
		writer.Close()
		reader.Close()
		clear(password)
		return nil, ErrRefused
	}
	if e = writer.Close(); e != nil {
		reader.Close()
		clear(password)
		return nil, ErrRefused
	}
	clear(password)
	return reader, nil
}

func (r *Runner) remember(execution string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.seen[execution] {
		return false
	}
	r.seen[execution] = true
	r.order = append(r.order, execution)
	if len(r.order) > maxRemembered {
		delete(r.seen, r.order[0])
		delete(r.unsent, r.order[0])
		r.order = r.order[1:]
	}
	return true
}

func (r *Runner) forget(execution string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.seen[execution] {
		return
	}
	delete(r.seen, execution)
	for index, value := range r.order {
		if value == execution {
			r.order = append(r.order[:index], r.order[index+1:]...)
			break
		}
	}
}

func (r *Runner) remembered(execution string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.seen[execution]
}
