package server

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/auditnet"
	"ur-backupos/internal/jobs"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/restgateway"
	native "ur-backupos/internal/restic"
	"ur-backupos/internal/secrets"
	"ur-backupos/internal/state"
	"ur-backupos/internal/testsupport"
)

// modelPlanAdapter stands in for the restore runtime of one plan.
type modelPlanAdapter struct {
	modelJobOwner
	scope  state.ClaimScope
	fenced bool
	check  func(context.Context) error
}

func (a *modelPlanAdapter) ClaimScope() state.ClaimScope { return a.scope }
func (a *modelPlanAdapter) Recover(ctx context.Context, inventory []state.Claim) error {
	if a.fenced {
		return jobs.ErrPlanFenced
	}
	if a.check != nil {
		return a.check(ctx)
	}
	return a.modelJobOwner.Recover(ctx, inventory)
}

type modelVerifier struct{}

func (modelVerifier) VerifyCompletion(context.Context, state.Claim, bool) (native.VerifiedAgentManifest, error) {
	return native.VerifiedAgentManifest{}, errors.New("no native model evidence")
}
func (modelVerifier) Close() error { return nil }

type planFixture struct {
	cfg       Config
	store     *state.Store
	recipient string
	fail      map[string]bool // plans whose restore inventory is refused
	fenced    map[string]bool // plans with an ended restore without a result
}

func newPlanFixture(t *testing.T, plans ...string) *planFixture {
	t.Helper()
	if !privatefs.Supported() {
		t.Skip("private state unsupported")
	}
	base := testsupport.TempDir(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	file := func(name string) string {
		p := filepath.Join(base, name)
		must(os.WriteFile(p, []byte("synthetic "+name), 0o600))
		return p
	}
	ctx := context.Background()
	store, err := state.Initialize(ctx, filepath.Join(base, "state"))
	must(err)
	t.Cleanup(func() { store.Close() })
	must(store.EnsureVault(ctx, state.LocalVaultCaller(), filepath.Join(base, "vault-key")))
	must(secrets.InitializeIdentity(filepath.Join(base, "agent-key")))
	recipient, err := secrets.ReadRecipient(filepath.Join(base, "agent-key", "recipient.txt"))
	must(err)
	must(os.Mkdir(filepath.Join(base, "programs"), 0o700))
	file("programs/restic")
	file("programs/" + launcherProgram)
	c := AgentPlans{Directory: filepath.Join(base, "plans"), RuntimeDirectory: filepath.Join(base, "plan-runtime"), ProgramDirectory: filepath.Join(base, "programs"), VaultIdentity: filepath.Join(base, "vault-key", "identity.txt")}
	must(InitializeAgentPlans(c))
	f := &planFixture{store: store, recipient: recipient, fail: map[string]bool{}, fenced: map[string]bool{}, cfg: Config{CertificateFile: file("cert"), KeyFile: file("key"), ClientCAFile: file("ca"), StateDir: store.Directory(), ManagedIdentities: true, AgentPlans: &c}}
	// The storage CA has to be a real certificate.
	must(os.WriteFile(f.cfg.ClientCAFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: issue(t, nil, 90, x509.ExtKeyUsageAny, false).der}), 0o600))
	for _, plan := range plans {
		f.register(t, plan)
	}
	return f
}

func (f *planFixture) register(t *testing.T, plan string) {
	t.Helper()
	ctx := context.Background()
	for _, err := range []error{
		f.store.CreateSource(ctx, state.Source{ID: "pc-" + plan, Kind: "linux"}),
		f.store.CreateTarget(ctx, state.Target{ID: "pool-" + plan, Kind: "s3"}),
		f.store.CreatePolicy(ctx, state.Policy{ID: plan, SourceID: "pc-" + plan, TargetID: "pool-" + plan}),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	for id, purpose := range map[string]string{"password": "restic-password", "access": "s3-access-key", "secret": "s3-secret-key"} {
		if err := f.store.PutVaultSecret(ctx, state.LocalVaultCaller(), state.VaultSecret{ID: id + "-" + plan, SourceID: "pc-" + plan, RepositoryID: "pool-" + plan, Purpose: purpose}, 0, []byte("synthetic-"+id)); err != nil {
			t.Fatal(err)
		}
	}
}

func (f *planFixture) spec(plan string) AgentPlan {
	ref := func(id string) state.VaultReference { return state.VaultReference{ID: id + "-" + plan, Version: 1} }
	return AgentPlan{PolicyID: plan, AgentID: "agent-" + plan, AgentRecipient: f.recipient, SourcePath: "/client/data", Endpoint: "https://127.0.0.1:9000", CACertPath: f.cfg.ClientCAFile, Bucket: "ubos-s-" + plan, Prefix: "repo", Password: ref("password"), AccessKey: ref("access"), SecretKey: ref("secret"), NativeRepositoryID: strings.Repeat("1", 64), NativeConfigSHA256: strings.Repeat("2", 64)}
}

// initialize creates what native.Initialize would create.
func modelInitialize(_ context.Context, c native.Config) error {
	return errors.Join(os.Mkdir(c.RuntimeDirectory, 0o700), os.Mkdir(c.SourceProcess.ScratchDirectory, 0o700))
}

func noTools(AgentPlans, planRecord) error { return nil }

func (f *planFixture) create(t *testing.T, plan string) {
	t.Helper()
	if err := createAgentPlan(context.Background(), f.cfg, f.store, nil, f.spec(plan), modelInitialize, noTools); err != nil {
		t.Fatal(plan, err)
	}
}

func (f *planFixture) opener() planOpener {
	return planOpener{
		tools: noTools,
		restore: func(c native.Config) (planAdapter, error) {
			if privateRuntime, err := os.Lstat(c.RuntimeDirectory); err != nil || !privateRuntime.IsDir() {
				return nil, errors.New("runtime missing")
			}
			b := c.Bindings[0]
			d := c.RestoreDestinations[0]
			return &modelPlanAdapter{modelJobOwner: modelJobOwner{done: make(chan struct{}), fail: f.fail[b.PolicyID]}, fenced: f.fenced[b.PolicyID], scope: state.ClaimScope{PolicyIDs: []string{b.PolicyID}, RestoreOnly: []string{b.PolicyID}, Kinds: []string{"restore"}, Restores: []state.RestoreClaimCapability{{PolicyID: b.PolicyID, DestinationID: d.ID(), DestinationDigest: d.Fingerprint(), Selection: state.RestoreLiteralV2}}}}, nil
		},
		completion: func(cfg Config, store *state.Store, _ *auditnet.Client) (*agentCompletionService, error) {
			c := *cfg.AgentCompletion
			return &agentCompletionService{verifier: modelVerifier{}, store: store, poll: time.Duration(c.PollMillis) * time.Millisecond, operation: time.Second, lease: time.Second}, nil
		},
	}
}

func (f *planFixture) open(t *testing.T) *planServices {
	t.Helper()
	s := openAgentPlans(f.cfg, f.store, nil, f.opener())
	t.Cleanup(func() {
		if s.jobs != nil {
			_ = errors.Join(s.dispatch.Close(), s.completion.Close(), s.jobs.Close())
			closeAgentRepositories(s.objects, s.gateway)
		}
	})
	return s
}

func planIDs(s *planServices) (ids []string) {
	for _, r := range s.records {
		ids = append(ids, r.PolicyID)
	}
	return ids
}

func TestAgentPlansOpenEveryBundleTogether(t *testing.T) {
	f := newPlanFixture(t, "a", "b")
	f.create(t, "a")
	f.create(t, "b")
	s := f.open(t)
	if !reflect.DeepEqual(planIDs(s), []string{"a", "b"}) || len(s.blocked) != 0 {
		t.Fatal(planIDs(s), s.blocked)
	}
	if !reflect.DeepEqual(s.dispatch.scope.PolicyIDs, []string{"a", "b"}) || len(s.jobs.restoreDestinations) != 2 || len(s.objects) != 2 || s.gateway == nil {
		t.Fatal("a plan is missing in one of the shared owners")
	}
	// The bundle names references only.
	raw, err := os.ReadFile(filepath.Join(f.cfg.AgentPlans.plan("a").bundle(), planBundleFile))
	if err != nil || strings.Contains(string(raw), "synthetic-") {
		t.Fatal("bundle unreadable or carries a key", err)
	}
}

func TestAgentPlansFaultBlocksOnlyItsPlan(t *testing.T) {
	rewrite := func(path string, data string) error {
		return os.WriteFile(path, []byte(data), 0o600)
	}
	for name, tc := range map[string]struct {
		damage func(*testing.T, *planFixture, planPaths) error
		want   PlanReason
	}{
		"interrupted setup": {func(_ *testing.T, _ *planFixture, p planPaths) error { return os.RemoveAll(p.bundle()) }, PlanIncomplete},
		"damaged bundle": {func(_ *testing.T, _ *planFixture, p planPaths) error {
			return rewrite(filepath.Join(p.bundle(), planBundleFile), "{")
		}, PlanDamaged},
		"bundle readable by all": {func(_ *testing.T, _ *planFixture, p planPaths) error {
			return os.Chmod(filepath.Join(p.bundle(), planBundleFile), 0o644)
		}, PlanDamaged},
		"damaged registration": {func(_ *testing.T, _ *planFixture, p planPaths) error { return os.RemoveAll(p.registry()) }, PlanDamaged},
		"foreign registration": {func(t *testing.T, f *planFixture, p planPaths) error {
			f.register(t, "c")
			f.create(t, "c")
			other := f.cfg.AgentPlans.plan("c")
			return errors.Join(os.RemoveAll(p.registry()), os.Rename(other.registry(), p.registry()), os.RemoveAll(other.base))
		}, PlanMismatch},
		"lost restore target": {func(_ *testing.T, _ *planFixture, p planPaths) error { return os.RemoveAll(p.target()) }, PlanUnusable},
		"another restore target": {func(_ *testing.T, _ *planFixture, p planPaths) error {
			return errors.Join(os.Rename(p.target(), p.target()+"-old"), os.Mkdir(p.target(), 0o700))
		}, PlanDirectory},
		"lost restore runtime": {func(_ *testing.T, _ *planFixture, p planPaths) error { return os.RemoveAll(p.runtime()) }, PlanUnusable},
	} {
		t.Run(name, func(t *testing.T) {
			f := newPlanFixture(t, "a", "b")
			f.create(t, "a")
			f.create(t, "b")
			if err := tc.damage(t, f, f.cfg.AgentPlans.plan("a")); err != nil {
				t.Fatal(err)
			}
			s := f.open(t)
			if !reflect.DeepEqual(planIDs(s), []string{"b"}) || !reflect.DeepEqual(s.blocked, []BlockedPlan{{"a", tc.want}}) {
				t.Fatal("active", planIDs(s), "blocked", s.blocked)
			}
			if !reflect.DeepEqual(s.dispatch.scope.PolicyIDs, []string{"b"}) {
				t.Fatal("blocked plan still hands out backups")
			}
		})
	}
}

func TestAgentPlansWithTheSameBucketBlockEachOther(t *testing.T) {
	f := newPlanFixture(t, "a", "b", "c")
	for _, plan := range []string{"a", "b", "c"} {
		f.create(t, plan)
	}
	p := f.cfg.AgentPlans.plan("b").bundle()
	raw, err := os.ReadFile(filepath.Join(p, planBundleFile))
	if err != nil {
		t.Fatal(err)
	}
	if err = errors.Join(os.RemoveAll(p), privatefs.CreateBundle(p, planBundleKind, map[string][]byte{planBundleFile: []byte(strings.Replace(string(raw), "ubos-s-b", "ubos-s-a", 1))})); err != nil {
		t.Fatal(err)
	}
	s := f.open(t)
	if !reflect.DeepEqual(planIDs(s), []string{"c"}) || !reflect.DeepEqual(s.blocked, []BlockedPlan{{"a", PlanMismatch}, {"b", PlanMismatch}}) {
		t.Fatal(planIDs(s), s.blocked)
	}
}

func TestUnreadablePlanDirectoryStillStartsWithoutJobs(t *testing.T) {
	f := newPlanFixture(t, "a")
	f.create(t, "a")
	if err := os.WriteFile(filepath.Join(f.cfg.AgentPlans.Directory, "note.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if s := f.open(t); s.jobs != nil || !reflect.DeepEqual(s.blocked, []BlockedPlan{{"", PlanUnreadable}}) {
		t.Fatal(s.blocked)
	}
}

func TestCreateAgentPlanRefusesAndRepeats(t *testing.T) {
	f := newPlanFixture(t, "a", "b")
	ctx := context.Background()
	c := *f.cfg.AgentPlans
	create := func(v AgentPlan, initialize func(context.Context, native.Config) error) error {
		return createAgentPlan(ctx, f.cfg, f.store, nil, v, initialize, noTools)
	}
	stop := errors.New("power loss")
	if err := create(f.spec("a"), func(context.Context, native.Config) error { return stop }); err == nil {
		t.Fatal("interrupted setup reported success")
	}
	if _, reason := readAgentPlan(c, "a"); reason != PlanIncomplete {
		t.Fatal(reason)
	}
	if err := create(f.spec("a"), modelInitialize); err != nil {
		t.Fatal("repetition refused", err)
	}
	aside, err := filepath.Glob(filepath.Join(c.Directory, planAsidePrefix+"a-*"))
	if err != nil || len(aside) != 1 {
		t.Fatal("interrupted attempt lost", aside, err)
	}
	if err := create(f.spec("a"), modelInitialize); err == nil {
		t.Fatal("complete plan replaced")
	}
	for name, change := range map[string]func(*AgentPlan){
		"unregistered":       func(v *AgentPlan) { v.PolicyID = "missing" },
		"path as name":       func(v *AgentPlan) { v.PolicyID = "../b" },
		"bucket of plan a":   func(v *AgentPlan) { v.Bucket = "ubos-s-a" },
		"agent of plan a":    func(v *AgentPlan) { v.AgentID = "agent-a" },
		"key of plan a":      func(v *AgentPlan) { v.SecretKey = f.spec("a").SecretKey },
		"no TLS":             func(v *AgentPlan) { v.Endpoint = "http://127.0.0.1:9000" },
		"no agent recipient": func(v *AgentPlan) { v.AgentRecipient = "age1invalid" },
	} {
		v := f.spec("b")
		change(&v)
		if err := create(v, modelInitialize); err == nil {
			t.Fatal("accepted:", name)
		}
	}
	if s := f.open(t); !reflect.DeepEqual(planIDs(s), []string{"a"}) {
		t.Fatal(planIDs(s), s.blocked)
	}
}

func (f *planFixture) owner(t *testing.T) *agentPlanOwner {
	t.Helper()
	o := newAgentPlanOwner(f.cfg, f.store, nil, f.open(t))
	o.ready = func(context.Context, []planRecord) bool { return true }
	o.initialize, o.tools, o.poll = modelInitialize, noTools, 10*time.Millisecond
	return o
}

func waitPhase(t *testing.T, o *agentPlanOwner, want PlanPhase) {
	t.Helper()
	for until := time.Now().Add(20 * time.Second); o.status().Phase != want; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(until) {
			t.Fatal("phase", o.status().Phase, "want", want)
		}
	}
}

func startPlans(t *testing.T, o *agentPlanOwner) <-chan error {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done, joined := make(chan error, 1), make(chan struct{})
	go func() { defer close(joined); done <- o.run(ctx) }()
	t.Cleanup(func() { cancel(); <-joined })
	return done
}

func TestNewPlanWaitsForTheRunningJobThenRestarts(t *testing.T) {
	f := newPlanFixture(t, "a", "b")
	f.create(t, "a")
	ctx := context.Background()
	if err := f.store.Enqueue(ctx, state.Job{ID: "running", PolicyID: "a"}); err != nil {
		t.Fatal(err)
	}
	claim, err := f.store.ClaimNext(ctx, time.Now().UTC(), 1, 10*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	o := f.owner(t)
	done := startPlans(t, o)
	waitPhase(t, o, PlansActive)
	operator := state.VaultCaller{Principal: access.Principal{ID: "operator", Role: access.BackupOperator, SourceIDs: []string{"pc-b"}, RepositoryIDs: []string{"pool-b"}}}
	if err := o.add(ctx, operator, f.spec("b")); err == nil {
		t.Fatal("backup operator set up a plan")
	}
	if err := o.add(ctx, state.LocalVaultCaller(), f.spec("b")); err != nil {
		t.Fatal(err)
	}
	if s := o.status(); s.Phase != PlansPending || !reflect.DeepEqual(s.New, []string{"b"}) {
		t.Fatal(s)
	}
	if err := f.store.Enqueue(ctx, state.Job{ID: "late", PolicyID: "b"}); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		t.Fatal("restarted next to a running job", err)
	case <-time.After(300 * time.Millisecond):
	}
	if _, err := f.store.ClaimNext(ctx, time.Now().UTC(), 8, time.Minute); !errors.Is(err, state.ErrNoJob) {
		t.Fatal("new job started before the restart", err)
	}
	if err := f.store.Resolve(ctx, claim, time.Now().UTC(), state.Outcome{JobID: claim.ID, ExecutionID: claim.ExecutionID, Status: state.Unknown}); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, ErrRestart) {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no restart after the last job")
	}
	if s := f.open(t); !reflect.DeepEqual(planIDs(s), []string{"a", "b"}) {
		t.Fatal("next start lost a plan", planIDs(s), s.blocked)
	}
}

func TestRefusedRestoreInventoryStopsAllJobsButNotTheServer(t *testing.T) {
	f := newPlanFixture(t, "a", "b")
	f.create(t, "a")
	f.create(t, "b")
	f.fail["a"] = true
	ctx := context.Background()
	if err := f.store.Enqueue(ctx, state.Job{ID: "waiting", PolicyID: "b"}); err != nil {
		t.Fatal(err)
	}
	o := f.owner(t)
	done := startPlans(t, o)
	waitPhase(t, o, PlansStopped)
	select {
	case err := <-done:
		t.Fatal("refused inventory ended the server", err)
	case <-time.After(200 * time.Millisecond):
	}
	for _, job := range agentDispatchInventory(t, f.store) {
		if job.State != "queued" {
			t.Fatal("job ran behind the barrier", job.State)
		}
	}
	if plan, finding := o.services.router.Refused(); plan != "a" || finding == nil {
		t.Fatal("the log does not name the plan", plan, finding)
	}
}

// Without a plan to blame, the log needs the reason itself.
func TestJobsThatCannotReadTheirListSayWhy(t *testing.T) {
	f := newPlanFixture(t, "a")
	f.create(t, "a")
	o := f.owner(t)
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	if err := o.services.jobs.start(context.Background()); err == nil || !strings.Contains(err.Error(), "state is closed") {
		t.Fatal("reason lost:", err)
	}
}

func TestRestoreWithoutResultStopsOnlyItsPlan(t *testing.T) {
	f := newPlanFixture(t, "a", "b")
	f.create(t, "a")
	f.create(t, "b")
	f.fenced["a"] = true
	o := f.owner(t)
	startPlans(t, o)
	waitPhase(t, o, PlansActive)
	if ids := o.services.jobs.runner.Adapter.(*jobs.Router).ClaimScope().PolicyIDs; !reflect.DeepEqual(ids, []string{"b"}) {
		t.Fatal(ids)
	}
}

// A plan whose startup check takes too long keeps only itself closed: for its
// restores, for the backups of its computer and for their verification.
func TestSlowStartupCheckStopsOnlyItsPlan(t *testing.T) {
	f := newPlanFixture(t, "a", "b")
	f.create(t, "a")
	f.create(t, "b")
	o := f.owner(t)
	o.services.jobs.adapter.(*routedJobAdapter).children[0].(*modelPlanAdapter).check = func(ctx context.Context) error {
		<-ctx.Done()
		return errors.New("engine canceled")
	}
	o.services.jobs.runner.RecoveryTimeout = 100 * time.Millisecond
	o.services.router.RetrySlow(500*time.Millisecond, 10*time.Millisecond)
	german := func(o *agentPlanOwner) string { return fmt.Sprint(plansView(browserView{}, o.status()).Rows) }
	startPlans(t, o)
	waitPhase(t, o, PlansActive)
	if s := o.status(); !reflect.DeepEqual(s.Held, []BlockedPlan{{"a", PlanSlow}}) || !strings.Contains(german(o), "{a queued Startprüfung dauert zu lange, wird wiederholt}") || !strings.Contains(german(o), "{b succeeded Aktiv}") {
		t.Fatal(s, german(o))
	}
	for _, held := range []func(string) bool{o.services.dispatch.held, o.services.completion.held} {
		if held == nil || !held("a") || held("b") {
			t.Fatal("backup or verification next to an unfinished check")
		}
	}
	for end := time.Now().Add(20 * time.Second); o.status().Held[0].Reason != PlanTooSlow; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("no end of the checks")
		}
	}
	if gap, reason := bundleGap("a", planRunFacts{Plans: ptr(o.status())}); gap != GapBlocked || reason != PlanTooSlow {
		t.Fatal(gap, reason)
	}
	if gap, _ := bundleGap("b", planRunFacts{Plans: ptr(o.status())}); gap != "" {
		t.Fatal("other plan stopped", gap)
	}
}

func ptr[T any](v T) *T { return &v }

func TestSlowStartupCheckOpensOrStopsAll(t *testing.T) {
	for name, then := range map[string]error{"complete": nil, "damaged": errors.New("damaged")} {
		t.Run(name, func(t *testing.T) {
			f := newPlanFixture(t, "a", "b")
			f.create(t, "a")
			f.create(t, "b")
			o := f.owner(t)
			finish := make(chan struct{})
			o.services.jobs.adapter.(*routedJobAdapter).children[0].(*modelPlanAdapter).check = func(ctx context.Context) error {
				select {
				case <-finish:
					return then
				case <-ctx.Done():
					return errors.New("engine canceled")
				}
			}
			o.services.jobs.runner.RecoveryTimeout = 100 * time.Millisecond
			o.services.router.RetrySlow(200 * time.Millisecond)
			done := startPlans(t, o)
			waitPhase(t, o, PlansActive)
			if len(o.status().Held) != 1 {
				t.Fatal(o.status())
			}
			close(finish)
			if then == nil {
				for end := time.Now().Add(20 * time.Second); len(o.status().Held) != 0; time.Sleep(10 * time.Millisecond) {
					if time.Now().After(end) {
						t.Fatal("plan stays closed")
					}
				}
				return
			}
			select {
			case err := <-done:
				if err == nil || errors.Is(err, ErrRestart) {
					t.Fatal(err)
				}
			case <-time.After(20 * time.Second):
				t.Fatal("server goes on next to damaged records")
			}
			if o.status().Phase != PlansStopped || !o.services.router.Held("b") {
				t.Fatal("other plan still open", o.status())
			}
		})
	}
}

func TestPlansWaitForTheStorage(t *testing.T) {
	f := newPlanFixture(t, "a")
	f.create(t, "a")
	status := http.StatusServiceUnavailable
	storage := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health/ready" || r.Header.Get("Authorization") != "" {
			t.Error("unexpected probe", r.URL.Path)
		}
		w.WriteHeader(status)
	}))
	defer storage.Close()
	ca := filepath.Join(testsupport.TempDir(t), "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: storage.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	records := []planRecord{{Endpoint: storage.URL, CACertPath: ca}}
	if storageReady(context.Background(), records) {
		t.Fatal("starting storage reported as ready")
	}
	status = http.StatusOK
	if !storageReady(context.Background(), records) {
		t.Fatal("ready storage refused")
	}
	if endpointReady(context.Background(), storage.URL, x509.NewCertPool()) {
		t.Fatal("untrusted storage accepted")
	}
	o := f.owner(t)
	open := make(chan struct{})
	o.ready = func(context.Context, []planRecord) bool {
		select {
		case <-open:
			return true
		default:
			return false
		}
	}
	startPlans(t, o)
	time.Sleep(100 * time.Millisecond)
	if o.status().Phase != PlansWaiting {
		t.Fatal("started without storage", o.status().Phase)
	}
	close(open)
	waitPhase(t, o, PlansActive)
}

func TestAgentPlansExcludeOtherJobSections(t *testing.T) {
	f := newPlanFixture(t)
	for name, change := range map[string]func(*Config){
		"dispatch":      func(c *Config) { c.AgentDispatch = &AgentDispatch{} },
		"completion":    func(c *Config) { c.AgentCompletion = &AgentCompletionJobs{} },
		"local jobs":    func(c *Config) { c.LocalJobs = &LocalJobs{} },
		"unmanaged":     func(c *Config) { c.ManagedIdentities = false },
		"relative path": func(c *Config) { p := *c.AgentPlans; p.Directory = "plans"; c.AgentPlans = &p },
	} {
		cfg := f.cfg
		change(&cfg)
		if validateAgentPlans(cfg) == nil {
			t.Fatal("accepted:", name)
		}
	}
	if err := validateAgentPlans(f.cfg); err != nil {
		t.Fatal(err)
	}
}

func TestProgramCopyMatchesItsDigest(t *testing.T) {
	f := newPlanFixture(t)
	c := *f.cfg.AgentPlans
	digest, err := c.launcherDigest()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.installTool(launcherProgram, launcherProgram, strings.Repeat("0", 64)); err == nil {
		t.Fatal("wrong program copied")
	}
	if left, err := os.ReadDir(filepath.Join(c.RuntimeDirectory, "tools")); err != nil || len(left) != 0 {
		t.Fatal("rejected copy left behind", left, err)
	}
	if err := c.installTool(launcherProgram, launcherProgram, digest); err != nil {
		t.Fatal(err)
	}
	// An update replaces the release program; the plan keeps its own version.
	if err := os.WriteFile(filepath.Join(c.ProgramDirectory, launcherProgram), []byte("newer"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := c.installTool(launcherProgram, launcherProgram, digest); err != nil {
		t.Fatal("existing copy not used", err)
	}
}

// The whole server: a damaged plan is shown, a new one ends Serve for the
// restart and the state lock is free again.
func TestServerShowsPlansAndEndsForARestart(t *testing.T) {
	f := newPlanFixture(t, "a", "b")
	f.create(t, "a")
	if err := os.WriteFile(filepath.Join(f.cfg.AgentPlans.plan("a").bundle(), planBundleFile), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, _, _, _ := fixture(t)
	cfg.StateDir, cfg.ManagedIdentities, cfg.AgentPlans = f.cfg.StateDir, true, f.cfg.AgentPlans
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := New(cfg)
	if err != nil {
		t.Fatal("damaged plan stopped the server:", err)
	}
	s.plans.poll, s.plans.initialize, s.plans.tools = 10*time.Millisecond, modelInitialize, noTools
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- s.Serve(context.Background(), listener) }()
	status, ok := s.PlanStatus()
	if !ok || !reflect.DeepEqual(status.Blocked, []BlockedPlan{{"a", PlanDamaged}}) {
		t.Fatal(status)
	}
	for _, language := range []string{"de", "en"} {
		rows := plansView(browserView{Language: language}, status)
		if rows == nil || len(rows.Rows) != 1 || rows.Rows[0].ID != "a" || rows.Rows[0].State != "failed" || (rows.Rows[0].Text == "Plan data damaged") != (language == "en") {
			t.Fatal(rows)
		}
	}
	if err := s.AddAgentPlan(context.Background(), state.LocalVaultCaller(), f.spec("b")); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, ErrRestart) {
			t.Fatal(err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("server did not end for the restart")
	}
	again, err := state.Open(context.Background(), cfg.StateDir)
	if err != nil {
		t.Fatal("state still locked after the restart request", err)
	}
	again.Close()
}

// A computer that is switched off keeps its offer for up to a day. Without a
// released key it cannot have started, so the offer must not delay a new plan.
func TestOfferWithoutReleasedKeyReturnsToTheQueue(t *testing.T) {
	store := agentDispatchEvidenceStore(t)
	agentDispatchEnroll(t, store)
	ctx := context.Background()
	registry, _ := agentDispatchRegistry(t, agentDispatchDailyRegistration("agent"))
	service := agentDispatchTestService(t, store, registry, 0)
	if err := store.Enqueue(ctx, state.Job{ID: "job", PolicyID: "daily"}); err != nil {
		t.Fatal(err)
	}
	if err := service.start(ctx); err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	for until := time.Now().Add(10 * time.Second); agentDispatchInventory(t, store)[0].State != "running"; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(until) {
			t.Fatal("backup not offered")
		}
	}
	store.PauseIntake()
	service.mu.Lock()
	for _, renewal := range service.renew {
		renewal.grant = grantDelivered
	}
	service.mu.Unlock()
	service.recallUnstarted(ctx)
	if idle, err := store.Idle(ctx); err != nil || idle {
		t.Fatal("backup with a released key recalled", err)
	}
	service.mu.Lock()
	for _, renewal := range service.renew {
		renewal.grant = grantOpen
	}
	service.mu.Unlock()
	service.recallUnstarted(ctx)
	if idle, err := store.Idle(ctx); err != nil || !idle {
		t.Fatal("offer without a released key still blocks the restart", err)
	}
	if job := agentDispatchInventory(t, store)[0]; job.State != "queued" || job.Attempt != 0 || job.ExecutionID != "" {
		t.Fatal("recalled backup lost an attempt", job.State, job.Attempt)
	}
	dir := store.Directory()
	if err := errors.Join(service.Close(), store.Close()); err != nil {
		t.Fatal(err)
	}
	again, err := state.Open(ctx, dir)
	if err != nil {
		t.Fatal("state rejected after the recall", err)
	}
	again.Close()
}

// An offer holds the locks of its computer and its target. A computer that is
// switched off must not get one: its restore and other computers would wait.
func TestOnlyPresentComputersGetOffers(t *testing.T) {
	store := agentDispatchEvidenceStore(t)
	agentDispatchEnroll(t, store)
	ctx := context.Background()
	registry, _ := agentDispatchRegistry(t, agentDispatchDailyRegistration("agent"))
	service := agentDispatchTestService(t, store, registry, 0)
	clock := time.Now()
	var mu sync.Mutex
	service.now = func() time.Time { mu.Lock(); defer mu.Unlock(); return clock }
	service.presence = time.Minute
	service.poll = time.Hour // passes run by hand below
	if err := store.Enqueue(ctx, state.Job{ID: "job", PolicyID: "daily"}); err != nil {
		t.Fatal(err)
	}
	if err := service.start(ctx); err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	check := func(step, want string) {
		t.Helper()
		if err := service.pass(ctx); err != nil {
			t.Fatal(err)
		}
		if job := agentDispatchInventory(t, store)[0]; job.State != want {
			t.Fatalf("%s: %s, want %s", step, job.State, want)
		}
	}
	silent := func() {
		mu.Lock()
		clock = clock.Add(service.presence + time.Second)
		mu.Unlock()
	}
	check("never seen", "queued")
	service.present("other")
	check("another computer seen", "queued")
	service.present("agent")
	service.held = func(policy string) bool { return policy == "daily" }
	check("seen, but its startup check is not complete", "queued")
	service.held = nil
	check("seen", "running")
	// The claim must still be valid when it goes back: renew it by hand,
	// because the clock of this test jumps.
	service.mu.Lock()
	var held *agentDispatchRenewal
	for _, renewal := range service.renew {
		held = renewal
	}
	service.mu.Unlock()
	if _, err := store.RenewClaim(ctx, held.claim, service.now().UTC(), 5*time.Minute); err != nil {
		t.Fatal(err)
	}
	service.mu.Lock()
	held.grant = grantDelivered
	service.mu.Unlock()
	b := service.policies["daily"]
	repository := restgateway.Binding{SourceID: b.SourceID(), RepositoryID: b.RepositoryID()}
	if leave, ok := service.admit("agent", repository, held.claim.ExecutionID); !ok {
		t.Fatal("running backup refused")
	} else {
		leave()
	}
	service.held = func(string) bool { return true }
	if _, ok := service.admit("agent", repository, held.claim.ExecutionID); ok {
		t.Fatal("repository open after damage was found")
	}
	service.held = nil
	silent()
	check("silent with a released key", "running")
	service.mu.Lock()
	held.grant = grantOpen
	service.mu.Unlock()
	check("silent without a key", "queued")
	mu.Lock()
	clock = clock.Add(6 * time.Second) // pause of a returned job
	mu.Unlock()
	check("still silent", "queued")
	service.present("agent")
	check("back again", "running")
}

// Restore and completion of a plan read its points by the same owner rule.
func TestPlanOwnerRuleReachesRestoreAndCompletion(t *testing.T) {
	for _, rule := range []bool{false, true} {
		p := AgentPlans{Directory: "/plans"}.profile(Config{}, planRecord{PolicyID: "daily", ServiceOwner: rule})
		if p.AgentCompletion.Bindings[0].ServiceOwner != rule || p.AgentCompletion.Bindings[0].RestoreOnly || p.LocalJobs.Bindings[0].ServiceOwner != rule {
			t.Fatal("owner rule of the plan lost", rule)
		}
	}
}

// Taking over a new plan starts the server again in the same process: whoever
// is signed in stays so and can go on, also for the second computer.
func TestSignInSurvivesThePlanTakeover(t *testing.T) {
	root := testsupport.TempDir(t)
	at := func(name string) string { return filepath.Join(root, name) }
	plans := AgentPlans{Directory: at("plans"), RuntimeDirectory: at("runtime"), ProgramDirectory: at("programs"), VaultIdentity: at("vault/identity.txt"), Setup: &PoolSetup{SpoolDirectory: at("spool"), Endpoint: "https://127.0.0.1:9120", CACertPath: at("ca.pem"), RecoveryRecipient: at("recipient.txt")}}
	if err := InitializeAgentPlans(plans); err != nil {
		t.Fatal(err)
	}
	var used *Config
	f, admin, _ := separateConsole(t, func(c *Config) { c.AgentPlans, used = &plans, c })
	cfg := *used
	f.stop()
	ended := f.server
	for range 2 {
		s, err := New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		s.AdoptSessions(ended)
		done := make(chan error, 1)
		go func() { done <- s.Run(context.Background()) }()
		for i := 0; ; i++ {
			c, err := net.Dial("tcp", cfg.WebListen)
			if err == nil {
				c.Close()
				break
			}
			if i == 100 {
				t.Fatal(err)
			}
			time.Sleep(20 * time.Millisecond)
		}
		if code, _ := catalogBrowserCall(t, f, admin, "GET", connectPath, nil); code != 200 {
			t.Error("signed out by the takeover", code)
		}
		if code, _ := catalogBrowserCall(t, f, admin, "POST", connectPath+"/resume", url.Values{"csrf": {admin.csrf}, "id": {"unknown"}}); code == 303 || code == 403 {
			t.Error("form refused after the takeover", code)
		}
		s.plans.requestRestart()
		select {
		case err = <-done:
		case <-time.After(20 * time.Second):
			t.Fatal("no end")
		}
		if err != ErrRestart { // exactly: cmd/urbackupos-server starts again only then
			t.Fatal(err)
		}
		ended = s
	}
}
