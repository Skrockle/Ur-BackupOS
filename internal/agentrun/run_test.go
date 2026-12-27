package agentrun

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"filippo.io/age"

	"ur-backupos/internal/agentwire"
	"ur-backupos/internal/identifiers"
	"ur-backupos/internal/secrets"
	"ur-backupos/internal/sourceexec"
	"ur-backupos/internal/sourceprofile"
	"ur-backupos/internal/testsupport"
)

const maxPipeBytes = agentwire.MaxRepositorySecretBytes + 1

var errLostGrant = errors.New("synthetic grant unavailable")

type fakeObservation struct {
	transport *fakeTransport
	offer     agentwire.Offer
	ctx       context.Context
	cancel    context.CancelFunc
}

func (f *fakeObservation) CurrentOffer() (agentwire.Offer, error) {
	return f.transport.current(f.offer)
}
func (f *fakeObservation) Context() context.Context { return f.ctx }
func (f *fakeObservation) Close()                   { f.cancel() }

type recorded struct {
	offer  agentwire.Offer
	status agentwire.Status
}

type fakeTransport struct {
	mu          sync.Mutex
	offer       agentwire.Offer
	watchCalls  int
	watched     []agentwire.Offer
	pollOffers  []agentwire.Offer
	renew       bool
	renewAfter  int // renew only from the call after this one on
	currentErr  error
	failAfter   int
	currentCall int
	reports     []recorded
	reportErr   map[int]error
	reportCalls int
}

func (f *fakeTransport) poll(ctx context.Context) ([]agentwire.Offer, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]agentwire.Offer(nil), f.pollOffers...), nil
}

func (f *fakeTransport) watch(ctx context.Context, offer agentwire.Offer, maximum time.Duration) (Observation, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.watchCalls++
	f.watched = append(f.watched, offer)
	if !time.Now().Before(offer.LeaseUntil) {
		return nil, errors.New("lease expired")
	}
	obs := &fakeObservation{transport: f, offer: offer}
	obs.ctx, obs.cancel = context.WithCancel(ctx)
	return obs, nil
}

func (f *fakeTransport) current(offer agentwire.Offer) (agentwire.Offer, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.currentCall++
	if f.currentErr != nil {
		return agentwire.Offer{}, f.currentErr
	}
	if f.failAfter > 0 && f.currentCall > f.failAfter {
		return agentwire.Offer{}, errors.New("watchdog stopped")
	}
	current := offer
	if f.renew && f.currentCall > f.renewAfter {
		current.LeaseUntil = offer.LeaseUntil.Add(time.Minute)
	}
	return current, nil
}

func (f *fakeTransport) report(ctx context.Context, offer agentwire.Offer, status agentwire.Status) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reportCalls++
	if e, ok := f.reportErr[f.reportCalls]; ok {
		return e
	}
	f.reports = append(f.reports, recorded{offer: offer, status: status})
	return nil
}

func (f *fakeTransport) snapshotReports() []recorded {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]recorded(nil), f.reports...)
}

func (f *fakeTransport) reportCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reportCalls
}

func (f *fakeTransport) watchCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.watchCalls
}

func (f *fakeTransport) watchedOffers() []agentwire.Offer {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]agentwire.Offer(nil), f.watched...)
}

type fakeExecution struct {
	eof     <-chan struct{}
	release <-chan struct{}
	err     error
}

func (e *fakeExecution) Wait() error {
	select {
	case <-e.eof:
		return nil
	case <-e.release:
		return e.err
	}
}

type fakeLauncher struct {
	mu         sync.Mutex
	profile    sourceprofile.Profile
	prepares   int
	starts     int
	plan       sourceexec.Plan
	password   []byte
	release    chan struct{}
	finishOnce sync.Once
	startErr   error
	waitErr    error
	eof        chan struct{}
	eofClosed  bool
	// Manifest mode: recorded starts and configurable start/exit results.
	manifestStarts    int
	manifestPlan      sourceexec.Plan
	manifestPassword  []byte
	manifestStartErr  error
	manifestWaitErr   error
	manifestBeforeRun bool
}

type manifestExecution struct {
	control *os.File
	err     error
}

func (e *manifestExecution) Wait() error {
	e.control.Close()
	return e.err
}

func (f *fakeLauncher) StartManifest(ctx context.Context, plan sourceexec.Plan, password, control *os.File) (Execution, error) {
	defer password.Close()
	data, e := io.ReadAll(io.LimitReader(password, maxPipeBytes))
	if e != nil || len(data) < 1 || len(data) > agentwire.MaxRepositorySecretBytes {
		control.Close()
		return nil, errors.New("fake manifest password pipe failed")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.manifestStarts++
	f.manifestPlan = plan
	f.manifestPassword = append([]byte(nil), data...)
	f.manifestBeforeRun = f.starts == 0
	if f.manifestStartErr != nil {
		control.Close()
		return nil, f.manifestStartErr
	}
	return &manifestExecution{control: control, err: f.manifestWaitErr}, nil
}

func (f *fakeLauncher) Prepare(binding agentwire.Binding) (sourceexec.Plan, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.prepares++
	return sourceexec.Plan{Format: 1, Profile: f.profile, Binding: binding}, nil
}

func (f *fakeLauncher) Start(ctx context.Context, plan sourceexec.Plan, password, control *os.File) (Execution, error) {
	defer password.Close()
	data, e := io.ReadAll(io.LimitReader(password, maxPipeBytes))
	if e != nil || len(data) < 1 || len(data) > agentwire.MaxRepositorySecretBytes {
		return nil, errors.New("fake password pipe failed")
	}
	f.mu.Lock()
	f.starts++
	f.plan = plan
	f.password = append([]byte(nil), data...)
	startErr, waitErr := f.startErr, f.waitErr
	release := f.release
	eof := make(chan struct{})
	if !f.eofClosed {
		f.eof = eof
	}
	f.mu.Unlock()
	if startErr != nil {
		control.Close()
		return nil, startErr
	}
	go func() {
		defer close(eof)
		_, _ = io.Copy(io.Discard, io.LimitReader(control, 1<<20))
		control.Close()
	}()
	return &fakeExecution{eof: eof, release: release, err: waitErr}, nil
}

func (f *fakeLauncher) started() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.starts
}

// finish simulates the finished native backup: the launcher process group
// ended and Wait returns.
func (f *fakeLauncher) finish() {
	f.mu.Lock()
	release := f.release
	f.mu.Unlock()
	f.finishOnce.Do(func() { close(release) })
}

func (f *fakeLauncher) prepared() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.prepares
}

func (f *fakeLauncher) observedEOF() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.eof == nil {
		return false
	}
	select {
	case <-f.eof:
		return true
	default:
		return false
	}
}

type fixture struct {
	transport *fakeTransport
	launcher  *fakeLauncher
	grant     *grantStub
	identity  string
	runner    *Runner
	offer     agentwire.Offer
	manifest  bool
}

type grantStub struct {
	mu    sync.Mutex
	calls int
	err   error
	data  []byte
}

func (g *grantStub) Grant(offer agentwire.Offer) ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.calls++
	if g.err != nil {
		return nil, g.err
	}
	return append([]byte(nil), g.data...), nil
}

func (g *grantStub) granted() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.calls
}

func newFixture(t *testing.T, change func(*fixture)) fixture {
	t.Helper()
	base := testsupport.TempDir(t)
	identityKey, e := age.GenerateX25519Identity()
	if e != nil {
		t.Fatal(e)
	}
	agentID, repoID := "agent", strings.Repeat("7", 64)
	configDigest := strings.Repeat("8", 64)
	profile := sourceprofile.Profile{Format: 1, PolicyID: "daily", SourceID: "source", RepositoryID: "repo", Root: base, Consistency: "live-files", ExplicitLive: true, Paths: []string{"."}}
	offer := agentwire.Offer{ProtocolVersion: agentwire.OfferVersion, JobID: "job", ExecutionID: strings.Repeat("a", 32), PolicyID: "daily", SourceID: "source", RepositoryID: "repo", Operation: "backup", LeaseUntil: time.Now().Add(5 * time.Minute).UTC(), StartBefore: time.Now().Add(time.Minute).UTC()}
	transport := &fakeTransport{offer: offer}
	launcher := &fakeLauncher{profile: profile, release: make(chan struct{})}
	grant := &grantStub{}
	f := fixture{transport: transport, launcher: launcher, grant: grant, identity: identityKey.String(), offer: offer}
	f.grant.data = sealedGrant(t, identityKey, offer, agentID, repoID, configDigest, "synthetic-repository-password")
	cfg := Config{
		Poll:               transport.poll,
		Watch:              transport.watch,
		Report:             transport.report,
		Grant:              grant.Grant,
		Launcher:           launcher,
		AgentID:            agentID,
		Identity:           identityKey.String(),
		Instance:           strings.Repeat("9", 32),
		Binding:            agentwire.Binding{SourceID: "source", RepositoryID: "repo", PolicyIDs: []string{"daily"}},
		NativeRepositoryID: repoID,
		NativeConfigSHA256: configDigest,
		MaximumMillis:      60000,
		WatchMaximum:       time.Minute,
	}
	if change != nil {
		change(&f)
		cfg.Manifest = f.manifest
	}
	runner, e := New(cfg)
	if e != nil {
		t.Fatal(e)
	}
	runner.reobserve = 300 * time.Millisecond
	f.runner = runner
	t.Cleanup(launcher.finish)
	return f
}

func sealedGrant(t *testing.T, identity *age.X25519Identity, expected agentwire.Offer, agentID, repositoryID, configDigest, password string) []byte {
	t.Helper()
	payload, e := json.Marshal(agentwire.SecretPayload{Format: 1, AgentID: agentID, Offer: expected, Purpose: "restic-password", NativeRepositoryID: repositoryID, NativeConfigSHA256: configDigest, Value: []byte(password)})
	if e != nil {
		t.Fatal(e)
	}
	sealed, e := secrets.Seal(payload, identity.Recipient().String())
	if e != nil {
		t.Fatal(e)
	}
	return sealed
}

func TestExecuteRefusesForeignDuplicateAndUnboundOffers(t *testing.T) {
	f := newFixture(t, nil)
	foreign := f.offer
	foreign.SourceID = "foreign"
	if e := f.runner.Execute(context.Background(), foreign); !errors.Is(e, ErrRefused) {
		t.Fatal("foreign offer accepted", e)
	}
	unbound := f.offer
	unbound.PolicyID = "other"
	if e := f.runner.Execute(context.Background(), unbound); !errors.Is(e, ErrRefused) {
		t.Fatal("unbound policy accepted", e)
	}
	if f.transport.watchCount() != 0 || f.grant.granted() != 0 || f.launcher.started() != 0 {
		t.Fatal("refused offer reached observation, grant or start work")
	}
	go func() { time.Sleep(50 * time.Millisecond); f.launcher.finish() }()
	if e := f.runner.Execute(context.Background(), f.offer); e != nil {
		t.Fatal("bound offer refused", e)
	}
	if e := f.runner.Execute(context.Background(), f.offer); !errors.Is(e, ErrRefused) {
		t.Fatal("duplicate execution repeated", e)
	}
	if f.launcher.started() != 1 {
		t.Fatal("duplicate execution started a second launcher", f.launcher.started())
	}
	if e := agentwire.SameExecution(f.launcher.plan.Offer, f.offer); !e {
		t.Fatal("launcher plan left the re-checked execution")
	}
	if f.launcher.plan.MaximumMillis != 60000 || !f.launcher.plan.StartBefore.Equal(f.offer.StartBefore) || f.launcher.plan.Instance != strings.Repeat("9", 32) {
		t.Fatal("launcher plan lost the locally bound run parameters")
	}
}

func TestExecuteRefusesGrantWithoutSameExecutionLeaseOrDigest(t *testing.T) {
	foreign := newFixture(t, nil)
	foreign.offer.ExecutionID = strings.Repeat("b", 32)
	wrong := newFixture(t, nil)
	wrong.grant.data = sealedGrant(t, mustIdentity(t), wrong.offer, "agent", strings.Repeat("f", 64), strings.Repeat("8", 64), "synthetic-repository-password")
	expired := newFixture(t, nil)
	expiredGrant := expired.offer
	expiredGrant.LeaseUntil = time.Now().Add(-time.Second).UTC()
	expired.grant.data = sealedGrant(t, mustIdentity(t), expiredGrant, "agent", strings.Repeat("7", 64), strings.Repeat("8", 64), "synthetic-repository-password")
	for name, f := range map[string]fixture{"same-execution": foreign, "repository-digest": wrong, "expired-lease": expired} {
		if e := f.runner.Execute(context.Background(), f.offer); !errors.Is(e, ErrRefused) {
			t.Fatal(name, "grant context accepted", e)
		}
		if f.launcher.started() != 0 || f.launcher.prepared() != 1 {
			t.Fatal(name, "refused grant reached the launcher", f.launcher.started())
		}
		if e := f.runner.Execute(context.Background(), f.offer); !errors.Is(e, ErrRefused) {
			t.Fatal(name, "refused grant repeated", e)
		}
	}
}

// The controller may renew the lease between the observation and the delivery.
// The single grant must not be lost: the agent observes again, then opens it.
func TestExecuteOpensGrantOfARenewedLeaseAfterObservingIt(t *testing.T) {
	for name, renew := range map[string]bool{"observed": true, "never observed": false} {
		f := newFixture(t, nil)
		renewed := f.offer
		renewed.LeaseUntil = f.offer.LeaseUntil.Add(time.Minute)
		key, e := age.ParseX25519Identity(f.identity)
		if e != nil {
			t.Fatal(e)
		}
		f.grant.data = sealedGrant(t, key, renewed, "agent", strings.Repeat("7", 64), strings.Repeat("8", 64), "synthetic-repository-password")
		f.transport.renew, f.transport.renewAfter = renew, 2
		go func() { time.Sleep(50 * time.Millisecond); f.launcher.finish() }()
		e = f.runner.Execute(context.Background(), f.offer)
		if renew && (e != nil || f.launcher.started() != 1 || !f.launcher.plan.Offer.LeaseUntil.Equal(renewed.LeaseUntil)) || !renew && (!errors.Is(e, ErrRefused) || f.launcher.started() != 0) {
			t.Fatal(name, e, f.launcher.started())
		}
		if f.grant.granted() != 1 {
			t.Fatal(name, "grant fetched again", f.grant.granted())
		}
	}
}

func mustIdentity(t *testing.T) *age.X25519Identity {
	t.Helper()
	key, e := age.GenerateX25519Identity()
	if e != nil {
		t.Fatal(e)
	}
	return key
}

func TestExecuteDefersLostGrantAndRefetchesByWatchdog(t *testing.T) {
	f := newFixture(t, nil)
	f.grant.err = errLostGrant
	if e := f.runner.Execute(context.Background(), f.offer); !errors.Is(e, ErrDeferred) {
		t.Fatal("lost grant not deferred", e)
	}
	if f.launcher.started() != 0 {
		t.Fatal("deferred run started the launcher")
	}
	if e := f.runner.Execute(context.Background(), f.offer); !errors.Is(e, ErrDeferred) {
		t.Fatal("deferred offer not re-fetched", e)
	}
	if f.grant.granted() != 2 {
		t.Fatal("lost grant repeated inline instead of by observation", f.grant.granted())
	}
}

func TestStatusBindsToRecheckedOfferAndIdenticalRepeatStaysAccepted(t *testing.T) {
	f := newFixture(t, nil)
	f.transport.renew = true
	f.transport.reportErr = map[int]error{1: errors.New("synthetic response lost")}
	renewed := f.offer
	renewed.LeaseUntil = f.offer.LeaseUntil.Add(time.Minute)
	go func() { time.Sleep(50 * time.Millisecond); f.launcher.finish() }()
	if e := f.runner.Execute(context.Background(), f.offer); e != nil {
		t.Fatal("renewed observation refused", e)
	}
	reports := f.transport.snapshotReports()
	if len(reports) != 2 || f.transport.reportCount() != 3 {
		t.Fatal("identical repeat did not retry", len(reports), f.transport.reportCount())
	}
	want := []struct {
		sequence uint64
		phase    string
	}{{1, "scanning"}, {2, "ended"}}
	for index, expect := range want {
		got := reports[index]
		if got.status.Sequence != expect.sequence || got.status.Phase != expect.phase {
			t.Fatal("status sequence or phase differs", index, got.status)
		}
		if !agentwire.SameExecution(got.offer, renewed) || !got.offer.LeaseUntil.Equal(renewed.LeaseUntil) {
			t.Fatal("status left the re-checked offer", index, got.offer, renewed)
		}
		if got.status.JobID != f.offer.JobID || got.status.ExecutionID != f.offer.ExecutionID || got.status.ProtocolVersion != agentwire.Version {
			t.Fatal("status left the bound execution", got.status)
		}
	}
	encoded, e := json.Marshal(reports[len(reports)-1].status)
	if e != nil {
		t.Fatal(e)
	}
	if _, e := agentwire.DecodeStatus(encoded); e != nil {
		t.Fatal("reported status violates the wire contract", e)
	}
}

func TestHandoffWipesPlaintextBufferAndKeepsPipeContent(t *testing.T) {
	password := []byte("synthetic-plain-buffer-wipe-check")
	reader, e := handoff(password)
	if e != nil {
		t.Fatal(e)
	}
	defer reader.Close()
	for index, value := range password {
		if value != 0 {
			t.Fatal("plaintext buffer survived the pipe handoff", index)
		}
	}
	data, e := io.ReadAll(io.LimitReader(reader, maxPipeBytes))
	if e != nil || string(data) != "synthetic-plain-buffer-wipe-check" {
		t.Fatal("pipe lost the handoff content", e)
	}
}

func TestExecuteRefusesExpiredStartWindowBeforeSecretWork(t *testing.T) {
	f := newFixture(t, nil)
	expired := f.offer
	expired.StartBefore = time.Now().Add(-time.Second).UTC()
	if e := f.runner.Execute(context.Background(), expired); !errors.Is(e, ErrRefused) {
		t.Fatal("expired start window accepted", e)
	}
	if f.grant.granted() != 0 || f.launcher.started() != 0 || f.transport.watchCount() != 0 {
		t.Fatal("expired start window reached secret or process work")
	}
}

func TestWatchdogStopEndsLauncherThroughControlEnd(t *testing.T) {
	f := newFixture(t, nil)
	f.transport.failAfter = 1
	done := make(chan error, 1)
	go func() { done <- f.runner.Execute(context.Background(), f.offer) }()
	select {
	case e := <-done:
		if e != nil {
			t.Fatal("watchdog stop refused the run", e)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("watchdog stop did not end the bounded run")
	}
	if !f.launcher.observedEOF() {
		t.Fatal("watchdog stop did not close the control end")
	}
	reports := f.transport.snapshotReports()
	if len(reports) != 2 || reports[0].status.Phase != "scanning" || reports[0].status.Sequence != 1 || reports[1].status.Phase != "awaiting_reconciliation" || reports[1].status.Sequence != 2 {
		t.Fatal("stopped run reported an unexpected observation", reports)
	}
}

func TestLauncherStartFailureRefusesWithoutRepeating(t *testing.T) {
	f := newFixture(t, nil)
	f.launcher.startErr = errors.New("synthetic start refused")
	if e := f.runner.Execute(context.Background(), f.offer); !errors.Is(e, ErrRefused) {
		t.Fatal("failed start not refused", e)
	}
	if e := f.runner.Execute(context.Background(), f.offer); !errors.Is(e, ErrRefused) {
		t.Fatal("failed start repeated", e)
	}
	if f.launcher.started() != 1 {
		t.Fatal("failed start reached the launcher twice", f.launcher.started())
	}
	if !identifiers.Valid(f.offer.JobID) {
		t.Fatal("synthetic offer invalid")
	}
}

func TestLoopSkipsSeenAndForeignOffers(t *testing.T) {
	f := newFixture(t, nil)
	seen := f.offer
	seen.ExecutionID = strings.Repeat("c", 32)
	foreign := f.offer
	foreign.SourceID = "foreign"
	f.transport.pollOffers = []agentwire.Offer{seen, foreign, f.offer}
	f.grant.err = errLostGrant
	if e := f.runner.remember(seen.ExecutionID); !e {
		t.Fatal("seen marker refused")
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- f.runner.Loop(ctx, time.Second) }()
	time.Sleep(200 * time.Millisecond)
	cancel()
	select {
	case e := <-done:
		if e == nil {
			t.Fatal("cancelled loop reported success")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancelled loop did not end")
	}
	watched := f.transport.watchedOffers()
	if len(watched) != 1 || !agentwire.SameExecution(watched[0], f.offer) {
		t.Fatal("loop watched the seen or foreign execution", watched)
	}
	if f.launcher.started() != 0 {
		t.Fatal("loop started a launcher for a deferred offer")
	}
}

func TestNewRejectsIncompleteOrOutOfBoundsConfiguration(t *testing.T) {
	f := newFixture(t, nil)
	valid := Config{
		Poll:               f.transport.poll,
		Watch:              f.transport.watch,
		Report:             f.transport.report,
		Grant:              f.grant.Grant,
		Launcher:           f.launcher,
		AgentID:            "agent",
		Identity:           f.identity,
		Instance:           strings.Repeat("9", 32),
		Binding:            agentwire.Binding{SourceID: "source", RepositoryID: "repo", PolicyIDs: []string{"daily"}},
		NativeRepositoryID: strings.Repeat("7", 64),
		NativeConfigSHA256: strings.Repeat("8", 64),
		MaximumMillis:      60000,
		WatchMaximum:       time.Minute,
	}
	if _, e := New(valid); e != nil {
		t.Fatal("valid configuration rejected", e)
	}
	for name, change := range map[string]func(*Config){
		"poll-nil":         func(c *Config) { c.Poll = nil },
		"watch-nil":        func(c *Config) { c.Watch = nil },
		"report-nil":       func(c *Config) { c.Report = nil },
		"grant-nil":        func(c *Config) { c.Grant = nil },
		"launcher-nil":     func(c *Config) { c.Launcher = nil },
		"agent-id":         func(c *Config) { c.AgentID = "bad id" },
		"binding":          func(c *Config) { c.Binding.PolicyIDs = nil },
		"instance":         func(c *Config) { c.Instance = "short" },
		"repository":       func(c *Config) { c.NativeRepositoryID = "short" },
		"config-digest":    func(c *Config) { c.NativeConfigSHA256 = "" },
		"identity-empty":   func(c *Config) { c.Identity = "" },
		"identity-bound":   func(c *Config) { c.Identity = strings.Repeat("x", 129) },
		"maximum-low":      func(c *Config) { c.MaximumMillis = 0 },
		"maximum-high":     func(c *Config) { c.MaximumMillis = int64(8 * 24 * time.Hour / time.Millisecond) },
		"watch-low":        func(c *Config) { c.WatchMaximum = 0 },
		"watch-high":       func(c *Config) { c.WatchMaximum = 8 * 24 * time.Hour },
		"digest-shape":     func(c *Config) { c.NativeConfigSHA256 = strings.Repeat("g", 64) },
		"repository-shape": func(c *Config) { c.NativeRepositoryID = strings.ToUpper(strings.Repeat("a", 64)) },
	} {
		broken := valid
		change(&broken)
		if _, e := New(broken); e == nil {
			t.Fatal("unsafe configuration accepted", name)
		}
	}
}

func TestExecuteReportsFailedTerminalOnWaitError(t *testing.T) {
	f := newFixture(t, nil)
	f.launcher.waitErr = errors.New("engine exited nonzero")
	go func() { time.Sleep(50 * time.Millisecond); f.launcher.finish() }()
	if e := f.runner.Execute(context.Background(), f.offer); e != nil {
		t.Fatal("failed execution errored the run", e)
	}
	reports := f.transport.snapshotReports()
	if len(reports) != 2 {
		t.Fatal("unexpected report count", len(reports))
	}
	final := reports[1].status
	if final.Sequence != 2 || final.Phase != "failed" || final.ErrorCode != "native_failure" {
		t.Fatal("nonzero launcher exit did not report the failed terminal observation", final)
	}
	encoded, e := json.Marshal(final)
	if e != nil {
		t.Fatal(e)
	}
	if _, e := agentwire.DecodeStatus(encoded); e != nil {
		t.Fatal("reported status violates the wire contract", e)
	}
}

func manifestFixture(t *testing.T) fixture {
	return newFixture(t, func(f *fixture) { f.manifest = true })
}

func TestManifestRunsFirstWithSamePasswordAndNativeIdentity(t *testing.T) {
	f := manifestFixture(t)
	go func() { time.Sleep(50 * time.Millisecond); f.launcher.finish() }()
	if e := f.runner.Execute(context.Background(), f.offer); e != nil {
		t.Fatal("manifest run errored", e)
	}
	l := f.launcher
	if l.manifestStarts != 1 || l.started() != 1 || !l.manifestBeforeRun {
		t.Fatal("manifest did not run once before the data backup", l.manifestStarts, l.started(), l.manifestBeforeRun)
	}
	if string(l.manifestPassword) != "synthetic-repository-password" || string(l.password) != string(l.manifestPassword) {
		t.Fatal("manifest and data run did not receive the one delivered password")
	}
	if f.grant.granted() != 1 {
		t.Fatal("second launcher start fetched a second grant", f.grant.granted())
	}
	if l.manifestPlan.NativeRepositoryID != strings.Repeat("7", 64) || l.manifestPlan.Instance != strings.Repeat("9", 32) || !agentwire.SameExecution(l.manifestPlan.Offer, f.offer) {
		t.Fatal("manifest plan lost its attribution", l.manifestPlan)
	}
	if l.plan.NativeRepositoryID != "" || !agentwire.SameExecution(l.plan.Offer, f.offer) {
		t.Fatal("data plan changed", l.plan)
	}
	reports := f.transport.snapshotReports()
	if len(reports) != 2 || reports[0].status.Phase != "scanning" || reports[0].status.Sequence != 1 || reports[1].status.Phase != "ended" || reports[1].status.Sequence != 2 {
		t.Fatal("manifest run changed the status sequence", reports)
	}
}

func TestManifestFailureNeverStartsDataBackup(t *testing.T) {
	f := manifestFixture(t)
	f.launcher.manifestWaitErr = errors.New("manifest run exited nonzero")
	if e := f.runner.Execute(context.Background(), f.offer); e != nil {
		t.Fatal("failed manifest errored the run", e)
	}
	if f.launcher.manifestStarts != 1 || f.launcher.started() != 0 {
		t.Fatal("data backup started without a confirmed manifest run", f.launcher.started())
	}
	reports := f.transport.snapshotReports()
	if len(reports) != 2 || reports[1].status.Phase != "failed" || reports[1].status.ErrorCode != "native_failure" || reports[1].status.Sequence != 2 {
		t.Fatal("manifest failure did not report the failed terminal observation", reports)
	}
	if e := f.runner.Execute(context.Background(), f.offer); !errors.Is(e, ErrRefused) || f.launcher.manifestStarts != 1 {
		t.Fatal("failed manifest execution repeated", e)
	}
}

func TestManifestStartRefusalStartsNothingAndReportsFailed(t *testing.T) {
	f := manifestFixture(t)
	f.launcher.manifestStartErr = errors.New("manifest launcher refused")
	if e := f.runner.Execute(context.Background(), f.offer); !errors.Is(e, ErrRefused) {
		t.Fatal("manifest start refusal accepted", e)
	}
	reports := f.transport.snapshotReports()
	if f.launcher.started() != 0 || len(reports) != 1 || reports[0].status.Phase != "failed" {
		t.Fatal("refused manifest start reached the data backup or was not reported", reports)
	}
}

// A terminal report that the controller did not take is repeated as long as the
// controller still offers the finished execution, and never invented.
func TestLostTerminalReportIsRepeatedWhileStillOffered(t *testing.T) {
	f := newFixture(t, nil)
	lost := errors.New("synthetic outage")
	f.transport.reportErr = map[int]error{2: lost, 3: lost, 4: lost}
	go func() { time.Sleep(50 * time.Millisecond); f.launcher.finish() }()
	if e := f.runner.Execute(context.Background(), f.offer); e != nil {
		t.Fatal(e)
	}
	if reports := f.transport.snapshotReports(); len(reports) != 1 {
		t.Fatal("outage did not swallow the end", reports)
	}
	for range 3 {
		f.runner.resend(context.Background(), f.offer)
	}
	reports := f.transport.snapshotReports()
	if len(reports) != 2 || reports[1].status.Phase != "ended" || reports[1].status.Sequence != 2 || f.transport.reportCount() != 5 {
		t.Fatal("end not repeated exactly until it was taken", reports, f.transport.reportCount())
	}
}

func TestManifestStaysOffWithoutOptIn(t *testing.T) {
	f := newFixture(t, nil)
	go func() { time.Sleep(50 * time.Millisecond); f.launcher.finish() }()
	if e := f.runner.Execute(context.Background(), f.offer); e != nil {
		t.Fatal(e)
	}
	if f.launcher.manifestStarts != 0 || f.launcher.started() != 1 {
		t.Fatal("manifest mode ran without explicit opt-in")
	}
}
