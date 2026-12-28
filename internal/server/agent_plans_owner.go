package server

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net/http"
	"os"
	"sort"
	"sync"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/auditnet"
	native "ur-backupos/internal/restic"
	"ur-backupos/internal/state"
)

// ErrRestart ends Serve after a new plan was written and no job was running.
// The process exits with its own code and the service manager starts it again.
var ErrRestart = errors.New("restart to take over new plans")

// PlanPhase is the state shared by all plans.
type PlanPhase string

const (
	PlansWaiting PlanPhase = "waiting" // storage not reachable yet
	PlansActive  PlanPhase = "active"
	PlansStopped PlanPhase = "stopped" // startup inventory refused: no job runs
	PlansPending PlanPhase = "pending" // restart as soon as no job runs
)

// PlanStatus is what the console may show: names and states only.
type PlanStatus struct {
	Phase   PlanPhase
	Active  []string
	New     []string
	Blocked []BlockedPlan
	Held    []BlockedPlan // active plans whose startup check is not complete
}

// agentPlanOwner starts the job owners of all plans behind the console and
// restarts the process for new bundles. Unlike a hand-written job section, a
// refused inventory must not take the console away: the appliance has no shell.
type agentPlanOwner struct {
	cfg        Config
	store      *state.Store
	witness    *auditnet.Client
	services   *planServices
	ready      func(context.Context, []planRecord) bool
	initialize func(context.Context, native.Config) error
	tools      func(AgentPlans, planRecord) error
	poll       time.Duration

	// busy delays the restart while a computer is being set up.
	busy func() bool
	// trial: a new version is not confirmed yet, nothing may change.
	trial func() bool
	// lifts moves plans to the current engine; empty when all have it.
	lifts     []planLift
	liftPause time.Duration
	current   func(AgentPlans) (engine, launcher, digest string, err error)

	create sync.Mutex // held while a bundle is written; the restart waits for it
	mu     sync.Mutex
	phase  PlanPhase
	added  []string
	closed []string // restores confirmed as aborted since the start
	notify chan struct{}
}

func newAgentPlanOwner(cfg Config, store *state.Store, witness *auditnet.Client, services *planServices) *agentPlanOwner {
	return &agentPlanOwner{cfg: cfg, store: store, witness: witness, services: services, ready: storageReady, initialize: initializeNativePlan, tools: nativePlanOpener.tools, poll: time.Second, lifts: outdatedPlans(*cfg.AgentPlans, services), liftPause: 10 * time.Minute, current: installCurrent, phase: PlansWaiting, notify: make(chan struct{}, 1)}
}

func (o *agentPlanOwner) status() PlanStatus {
	o.mu.Lock()
	defer o.mu.Unlock()
	s := PlanStatus{Phase: o.phase, New: append([]string(nil), o.added...), Blocked: append([]BlockedPlan(nil), o.services.blocked...)}
	for _, r := range o.services.records {
		s.Active = append(s.Active, r.PolicyID)
	}
	if r := o.services.router; r != nil {
		if r.Halted() {
			s.Phase = PlansStopped
		}
		for _, c := range r.Slow() {
			reason := PlanSlow
			if c.Final {
				reason = PlanTooSlow
			}
			s.Held = append(s.Held, BlockedPlan{c.PolicyID, reason})
		}
	}
	if len(o.added)+len(o.closed) > 0 {
		s.Phase = PlansPending
	}
	return s
}

func (o *agentPlanOwner) setPhase(p PlanPhase) {
	o.mu.Lock()
	o.phase = p
	o.mu.Unlock()
}

// add writes the bundle and requests the restart. It does not check a browser
// session; the caller must have done that for this very request.
func (o *agentPlanOwner) add(ctx context.Context, caller state.VaultCaller, plan AgentPlan) error {
	if !caller.Principal.Allows(access.ManageConfiguration, access.Scope{}) {
		return errors.New("plan setup requires an administrator")
	}
	o.create.Lock()
	defer o.create.Unlock()
	if err := createAgentPlan(ctx, o.cfg, o.store, o.witness, plan, o.initialize, o.tools); err != nil {
		return err
	}
	o.restart(plan.PolicyID)
	return nil
}

// restart lets no new job start; run ends as soon as none is running.
func (o *agentPlanOwner) restart(plan string) {
	o.mu.Lock()
	o.added = append(o.added, plan)
	sort.Strings(o.added)
	o.mu.Unlock()
	o.requestRestart()
}

func (o *agentPlanOwner) requestRestart() {
	o.store.PauseIntake()
	select {
	case o.notify <- struct{}{}:
	default:
	}
}

// run returns ErrRestart when the process should start again, or an error when
// a running job owner ended by itself.
func (o *agentPlanOwner) run(ctx context.Context) error {
	ended := make(chan error, 1)
	starting := make(chan struct{})
	jobCtx, stop := context.WithCancel(ctx)
	go func() { defer close(starting); o.startJobs(jobCtx, ended) }()
	defer func() { stop(); <-starting }()
	select {
	case <-ctx.Done():
		return nil
	case err := <-ended:
		return err
	case <-o.notify:
	}
	ticker := time.NewTicker(o.poll)
	defer ticker.Stop()
	for {
		if o.services.dispatch != nil {
			o.services.dispatch.recallUnstarted(ctx)
		}
		if o.idle(ctx) {
			return ErrRestart
		}
		select {
		case <-ctx.Done():
			return nil
		case err := <-ended:
			return err
		case <-ticker.C:
		}
	}
}

func (o *agentPlanOwner) idle(ctx context.Context) bool {
	// A pending system restart takes the new plans over as well.
	if o.store.IntakeHeld() || !o.create.TryLock() {
		return false
	}
	defer o.create.Unlock()
	if o.busy != nil && o.busy() {
		return false
	}
	idle, err := o.store.Idle(ctx)
	return err == nil && idle
}

func (o *agentPlanOwner) startJobs(ctx context.Context, ended chan<- error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	s := o.services
	if s.jobs == nil {
		o.setPhase(PlansActive)
		return
	}
	// The inventory reads finished restores from the storage. Starting it
	// before RustFS is up would stop all jobs for good: only the end of the
	// time is repeated, a refused inventory is not.
	for !o.ready(ctx, s.records) {
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * o.poll):
		}
	}
	for _, start := range []func(context.Context) error{s.jobs.start, s.completion.start, s.dispatch.start} {
		if err := start(ctx); err != nil {
			// Returning cancels the owners that did start: all or none.
			if ctx.Err() == nil {
				o.setPhase(PlansStopped)
				o.logRefusal(err)
			}
			return
		}
	}
	o.setPhase(PlansActive)
	lifted := make(chan struct{})
	go func() { defer close(lifted); o.lift(ctx) }()
	defer func() { cancel(); <-lifted }()
	select {
	case <-ctx.Done():
		return
	case <-s.jobs.Done():
	case <-s.completion.Done():
	case <-s.dispatch.Done():
	}
	if ctx.Err() == nil {
		o.logRefusal(nil)
		ended <- errors.New("plan job owner stopped unexpectedly")
	}
}

// logRefusal tells the log of the server which plan closed all of them and why.
func (o *agentPlanOwner) logRefusal(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "server: jobs stay stopped:", err)
	}
	if o.services.router == nil {
		return
	}
	if plan, finding := o.services.router.Refused(); finding != nil {
		fmt.Fprintf(os.Stderr, "server: startup check of plan %s refused: %v\n", plan, finding)
	}
}

// storageReady asks every storage endpoint for its readiness without a key.
func storageReady(ctx context.Context, records []planRecord) bool {
	seen := map[string]bool{}
	for _, r := range records {
		key := r.Endpoint + "\n" + r.CACertPath
		if seen[key] {
			continue
		}
		seen[key] = true
		pem, err := os.ReadFile(r.CACertPath)
		roots := x509.NewCertPool()
		if err != nil || !roots.AppendCertsFromPEM(pem) || !endpointReady(ctx, r.Endpoint, roots) {
			return false
		}
	}
	return true
}

func endpointReady(ctx context.Context, endpoint string, roots *x509.CertPool) bool {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"/health/ready", nil)
	if err != nil {
		return false
	}
	transport := &http.Transport{Proxy: nil, DisableKeepAlives: true, TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}}
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(request)
	if err != nil {
		return false
	}
	response.Body.Close()
	return response.StatusCode == http.StatusOK
}

// AddAgentPlan writes the bundle of a prepared source. The plan starts to run
// after the server restarted itself, which waits until no job is running.
func (s *Server) AddAgentPlan(ctx context.Context, caller state.VaultCaller, plan AgentPlan) error {
	if s.plans == nil {
		return errors.New("agent plans are not configured")
	}
	return s.plans.add(ctx, caller, plan)
}

// PlanStatus reports the plans of this process; ok is false without the
// agent_plans section.
func (s *Server) PlanStatus() (status PlanStatus, ok bool) {
	if s.plans == nil {
		return PlanStatus{}, false
	}
	return s.plans.status(), true
}
