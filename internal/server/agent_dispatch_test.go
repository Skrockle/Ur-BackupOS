package server

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/agentbinding"
	"ur-backupos/internal/agentwire"
	"ur-backupos/internal/load"
	native "ur-backupos/internal/restic"
	"ur-backupos/internal/secrets"
	"ur-backupos/internal/state"
	"ur-backupos/internal/testsupport"
)

func agentDispatchEvidenceStore(t *testing.T) *state.Store {
	t.Helper()
	store := modelJobStore(t)
	ctx := context.Background()
	for _, err := range []error{
		store.CreateSource(ctx, state.Source{ID: "source", Kind: "linux"}),
		store.CreateTarget(ctx, state.Target{ID: "repo", Kind: "local"}),
		store.CreatePolicy(ctx, state.Policy{ID: "daily", SourceID: "source", TargetID: "repo"}),
		store.CreateSource(ctx, state.Source{ID: "local-source", Kind: "linux"}),
		store.CreateTarget(ctx, state.Target{ID: "local-repo", Kind: "local"}),
		store.CreatePolicy(ctx, state.Policy{ID: "local-only", SourceID: "local-source", TargetID: "local-repo"}),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	return store
}

func agentDispatchEvidenceSample(at time.Time) load.Sample {
	return load.Sample{At: at, CPU: 20, Memory: 20, IOPressure: 1, NetworkBytesPerSecond: 1, Valid: true}
}

func agentDispatchEnroll(t *testing.T, store *state.Store) string {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC()
	ca := issue(t, nil, 70, x509.ExtKeyUsageAny, false)
	client := issue(t, &ca, 71, x509.ExtKeyUsageClientAuth, false)
	leaf, err := x509.ParseCertificate(client.der)
	if err != nil {
		t.Fatal(err)
	}
	authority, err := x509.ParseCertificate(ca.der)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(authority)
	credential, err := access.VerifyClientCertificate(leaf, roots, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	token, err := store.InviteIdentity(ctx, access.Principal{ID: "agent", Role: access.Agent, SourceIDs: []string{"source"}, RepositoryIDs: []string{"repo"}}, credential, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.EnrollIdentity(ctx, token, credential, now); err != nil {
		t.Fatal(err)
	}
	return credential.Fingerprint()
}

// agentDispatchRegistry writes the private registration bundle and returns the
// opened registry plus its directory.
func agentDispatchRegistry(t *testing.T, registrations ...agentbinding.Registration) (*agentbinding.Registry, string) {
	t.Helper()
	keys := filepath.Join(t.TempDir(), "keys")
	if err := secrets.InitializeIdentity(keys); err != nil {
		t.Fatal(err)
	}
	for i := range registrations {
		registrations[i].RecipientFile = filepath.Join(keys, "recipient.txt")
		if registrations[i].NativeRepositoryID == "" {
			registrations[i].NativeRepositoryID = strings.Repeat("1", 64)
			registrations[i].NativeConfigSHA256 = strings.Repeat("2", 64)
		}
	}
	bundle := filepath.Join(t.TempDir(), "bindings")
	if err := agentbinding.Initialize(bundle, registrations); err != nil {
		t.Fatal(err)
	}
	registry, err := agentbinding.Open(bundle)
	if err != nil {
		t.Fatal(err)
	}
	return registry, bundle
}

func agentDispatchDailyRegistration(agent string) agentbinding.Registration {
	return agentbinding.Registration{AgentID: agent, PolicyID: "daily", SourceID: "source", RepositoryID: "repo", SecretID: "repository-password", SecretVersion: 1}
}

func agentDispatchTestService(t *testing.T, store *state.Store, registry *agentbinding.Registry, quiet time.Duration) *agentDispatchService {
	t.Helper()
	service, err := newAgentDispatchService(store, registry, 1, 100*time.Millisecond, time.Second, time.Hour, quiet)
	if err != nil {
		t.Fatal(err)
	}
	return service
}

func agentDispatchInventory(t *testing.T, store *state.Store) []state.Claim {
	t.Helper()
	inventory, err := store.Inventory(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return inventory
}

func TestAgentDispatchOwnerBindsRegisteredPolicyBackupAndRenewsLease(t *testing.T) {
	store := agentDispatchEvidenceStore(t)
	fingerprint := agentDispatchEnroll(t, store)
	ctx := context.Background()
	if err := store.Enqueue(ctx, state.Job{ID: "job", PolicyID: "daily"}); err != nil {
		t.Fatal(err)
	}
	if err := store.Enqueue(ctx, state.Job{ID: "local-job", PolicyID: "local-only"}); err != nil {
		t.Fatal(err)
	}
	registry, _ := agentDispatchRegistry(t, agentDispatchDailyRegistration("agent"))
	// A lease of several seconds keeps the proof independent of scheduler delays.
	const lease = 4 * time.Second
	service, err := newAgentDispatchService(store, registry, 1, 100*time.Millisecond, lease, time.Hour, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err = service.start(ctx); err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	inventory := agentDispatchInventory(t, store)
	if len(inventory) != 2 {
		t.Fatal("unexpected inventory", inventory)
	}
	var dispatched, local state.Claim
	for _, claim := range inventory {
		switch claim.ID {
		case "job":
			dispatched = claim
		case "local-job":
			local = claim
		}
	}
	if dispatched.State != "running" || dispatched.Reconciling {
		t.Fatalf("registered policy backup was not claimed for dispatch: %+v", dispatched)
	}
	offers, err := store.AgentOffers(ctx, fingerprint, time.Now().UTC())
	if err != nil || len(offers) != 1 || offers[0].ExecutionID != dispatched.ExecutionID || offers[0].PolicyID != "daily" {
		t.Fatalf("dispatched execution was not offered to its agent: %v %+v", err, offers)
	}
	if local.State != "queued" || local.ExecutionID != "" {
		t.Fatalf("unregistered policy was claimed: %+v", local)
	}
	// The owner keeps the lease alive while the agent runs.
	time.Sleep(lease + 300*time.Millisecond)
	offers, err = store.AgentOffers(ctx, fingerprint, time.Now().UTC())
	if err != nil || len(offers) != 1 || offers[0].ExecutionID != dispatched.ExecutionID {
		t.Fatalf("dispatch lease was not renewed: %v %+v", err, offers)
	}
}

// agentDispatchExpired leaves one execution behind whose lease lapsed: the
// productive expiry transition keeps its identity and attempt as reconciling.
func agentDispatchExpired(t *testing.T, store *state.Store, fingerprint string, at time.Time, observation string) state.Claim {
	t.Helper()
	ctx := context.Background()
	claim, err := store.ClaimNextObserved(ctx, at, 1, time.Second, agentDispatchEvidenceSample(at))
	if err != nil {
		t.Fatal(err)
	}
	if err = store.BindAgentDispatch(ctx, claim, "agent", at); err != nil {
		t.Fatal(err)
	}
	if observation != "" {
		report := agentwire.Status{ProtocolVersion: agentwire.Version, JobID: claim.ID, ExecutionID: claim.ExecutionID, Sequence: 1, Phase: observation}
		data, err := json.Marshal(report)
		if err != nil {
			t.Fatal(err)
		}
		if err = store.RecordAgentStatus(ctx, fingerprint, data, at); err != nil {
			t.Fatal(err)
		}
	}
	recoverAt := at.Add(2 * time.Second)
	reconciling, err := store.ClaimNextObserved(ctx, recoverAt, 1, time.Second, agentDispatchEvidenceSample(recoverAt))
	if err != nil {
		t.Fatal(err)
	}
	if !reconciling.Reconciling || reconciling.ExecutionID != claim.ExecutionID || reconciling.Attempt != claim.Attempt {
		t.Fatalf("expiry did not reconcile the execution: %+v", reconciling)
	}
	return claim
}

func TestAgentDispatchOwnerFencesReconcilingClaimWithoutAbsenceEvidence(t *testing.T) {
	for _, scenario := range []struct {
		name        string
		observation string
		quiet       time.Duration
		window      bool
		requeue     bool
	}{
		{name: "default profile never retries"},
		{name: "recorded progress blocks retry", observation: "scanning", quiet: time.Hour, window: true},
		{name: "closed window and silence requeues", quiet: time.Hour, window: true, requeue: true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			store := agentDispatchEvidenceStore(t)
			fingerprint := agentDispatchEnroll(t, store)
			ctx := context.Background()
			at := time.Now().UTC()
			if scenario.window {
				pool := state.JobPool{ID: "night", Zone: "UTC", Hour: at.Hour(), Minute: at.Minute(), WindowMinutes: 5, MaxParallel: 2, CPU: 75, Memory: 85, IOPressure: 10, NetworkMbps: 800, StartGapSeconds: 5, PolicyIDs: []string{"daily"}}
				if err := store.CreateJobPool(ctx, state.LocalVaultCaller(), pool); err != nil {
					t.Fatal(err)
				}
			}
			if err := store.Enqueue(ctx, state.Job{ID: "job", PolicyID: "daily"}); err != nil {
				t.Fatal(err)
			}
			claim := agentDispatchExpired(t, store, fingerprint, at, scenario.observation)
			registry, _ := agentDispatchRegistry(t, agentDispatchDailyRegistration("agent"))
			service := agentDispatchTestService(t, store, registry, scenario.quiet)
			// The owner evaluates the fenced execution long after the durable
			// start window closed, so only the absence evidence decides.
			clock := at.Add(2 * time.Hour)
			if scenario.window {
				if claim.StartBefore.IsZero() {
					t.Fatal("pooled claim lost its durable start deadline")
				}
				clock = claim.StartBefore.Add(time.Hour + time.Minute)
			}
			service.now = func() time.Time { return clock }
			if err := service.start(ctx); err != nil {
				t.Fatal(err)
			}
			defer service.Close()
			inventory := agentDispatchInventory(t, store)
			if len(inventory) != 1 {
				t.Fatal("unexpected inventory", inventory)
			}
			after := inventory[0]
			if scenario.requeue {
				if after.State != "queued" || after.Attempt != claim.Attempt || after.ExecutionID != "" {
					t.Fatalf("safe retry did not requeue the dead execution: %+v", after)
				}
				return
			}
			if after.State != "reconciling" || after.ExecutionID != claim.ExecutionID || after.Attempt != claim.Attempt {
				t.Fatalf("insufficient evidence changed the fenced execution: %+v", after)
			}
			offers, err := store.AgentOffers(ctx, fingerprint, time.Now().UTC())
			if err != nil || len(offers) != 0 {
				t.Fatalf("reconciling execution was re-dispatched: %v %+v", err, offers)
			}
		})
	}
}

func TestAgentDispatchConstructorGating(t *testing.T) {
	if service, err := newAgentDispatch(Config{}, nil, false); service != nil || err != nil {
		t.Fatal("nil profile constructed a service", err)
	}
	store := agentDispatchEvidenceStore(t)
	registry, bundle := agentDispatchRegistry(t, agentDispatchDailyRegistration("agent"))
	if registry == nil {
		t.Fatal("registry unavailable")
	}
	profile := &AgentDispatch{RegistryDirectory: bundle, Workers: 1, PollMillis: 1000, LeaseMillis: 60000, MaxRunMillis: 3600000, ReconcileQuietMillis: 3600000}
	cfg := Config{ManagedIdentities: true, AgentDispatch: profile}
	if _, err := newAgentDispatch(cfg, nil, false); err == nil {
		t.Fatal("missing state constructed a service")
	}
	unmanaged := cfg
	unmanaged.ManagedIdentities = false
	if _, err := newAgentDispatch(unmanaged, store, false); err == nil {
		t.Fatal("unmanaged identities constructed a service")
	}
	if _, err := newAgentDispatch(cfg, store, true); err == nil {
		t.Fatal("recovery administration constructed a service")
	}
	for _, change := range []func(*AgentDispatch){
		func(d *AgentDispatch) { d.Workers = 0 },
		func(d *AgentDispatch) { d.Workers = 9 },
		func(d *AgentDispatch) { d.PollMillis = 1 },
		func(d *AgentDispatch) { d.LeaseMillis = 999 },
		func(d *AgentDispatch) { d.MaxRunMillis = 0 },
		func(d *AgentDispatch) { d.ReconcileQuietMillis = 1000 },
	} {
		invalid := cfg
		copy := *profile
		change(&copy)
		invalid.AgentDispatch = &copy
		if _, err := newAgentDispatch(invalid, store, false); err == nil {
			t.Fatal("unbounded or unqualified profile constructed a service")
		}
	}
	missing := cfg
	missing.AgentDispatch = &AgentDispatch{RegistryDirectory: filepath.Join(t.TempDir(), "missing"), Workers: 1, PollMillis: 1000, LeaseMillis: 60000, MaxRunMillis: 3600000}
	if _, err := newAgentDispatch(missing, store, false); err == nil {
		t.Fatal("missing registry constructed a service")
	}
	// A policy that the private registry binds but the store never provisioned.
	_, otherBundle := agentDispatchRegistry(t, agentbinding.Registration{AgentID: "agent", PolicyID: "unprovisioned", SourceID: "source", RepositoryID: "repo", SecretID: "repository-password", SecretVersion: 1})
	unprovisioned := cfg
	unprovisioned.AgentDispatch = &AgentDispatch{RegistryDirectory: otherBundle, Workers: 1, PollMillis: 1000, LeaseMillis: 60000, MaxRunMillis: 3600000}
	if _, err := newAgentDispatch(unprovisioned, store, false); err == nil {
		t.Fatal("unprovisioned policy constructed a service")
	}
	// A registration whose source/repository differ from the stored policy.
	_, mismatchBundle := agentDispatchRegistry(t, agentbinding.Registration{AgentID: "agent", PolicyID: "daily", SourceID: "local-source", RepositoryID: "local-repo", SecretID: "repository-password", SecretVersion: 1})
	mismatch := cfg
	mismatch.AgentDispatch = &AgentDispatch{RegistryDirectory: mismatchBundle, Workers: 1, PollMillis: 1000, LeaseMillis: 60000, MaxRunMillis: 3600000}
	if _, err := newAgentDispatch(mismatch, store, false); err == nil {
		t.Fatal("registration/policy mismatch constructed a service")
	}
	// The local runner must own disjoint policies; a double owner is refused.
	overlap := cfg
	overlap.LocalJobs = &LocalJobs{Bindings: []native.Binding{{PolicyID: "daily"}}}
	if _, err := newAgentDispatch(overlap, store, false); err == nil {
		t.Fatal("overlapping local and agent policy constructed a service")
	}
	// A restore-only local binding never claims the policy's backups and holds
	// no local source, so it is no second backup owner of the agent policy.
	restoreOnly := cfg
	restoreOnly.LocalJobs = &LocalJobs{RuntimeDirectory: t.TempDir(), Bindings: []native.Binding{{PolicyID: "daily", SourcePath: "/client/only/path", RepositoryPath: t.TempDir(), RestoreOnly: true}}}
	if service, err := newAgentDispatch(restoreOnly, store, false); err != nil || service == nil {
		t.Fatal("restore-only local binding refused as a second backup owner", err)
	} else if err := service.Close(); err != nil {
		t.Fatal(err)
	}
	service, err := newAgentDispatch(cfg, store, false)
	if err != nil || service == nil {
		t.Fatal("bounded profile refused", err)
	}
	if len(service.scope.PolicyIDs) != 1 || service.scope.PolicyIDs[0] != "daily" || len(service.scope.Kinds) != 1 || service.scope.Kinds[0] != "backup" {
		t.Fatalf("claim scope differs from the private registration: %+v", service.scope)
	}
	if err := service.Close(); err != nil {
		t.Fatal(err)
	}
}

// The productive profile is an explicit private server section: it is started
// with the server, claims one registered backup and shuts down cleanly.
func TestAgentDispatchServerProfileStartsAndStops(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("state platform unqualified")
	}
	cfg, _, _, _ := fixture(t)
	cfg.StateDir = filepath.Join(testsupport.TempDir(t), "controller")
	cfg.ManagedIdentities = true
	ctx := context.Background()
	store, err := state.Initialize(ctx, cfg.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, err := range []error{
		store.CreateSource(ctx, state.Source{ID: "source", Kind: "linux"}),
		store.CreateTarget(ctx, state.Target{ID: "repo", Kind: "local"}),
		store.CreatePolicy(ctx, state.Policy{ID: "daily", SourceID: "source", TargetID: "repo"}),
		store.Enqueue(ctx, state.Job{ID: "job", PolicyID: "daily"}),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	fingerprint := agentDispatchEnroll(t, store)
	_, bundle := agentDispatchRegistry(t, agentDispatchDailyRegistration("agent"))
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	cfg.AgentDispatch = &AgentDispatch{RegistryDirectory: bundle, Workers: 1, PollMillis: 100, LeaseMillis: 60000, MaxRunMillis: 3600000}
	server, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		t.Fatal(err)
	}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- server.Serve(runCtx, listener) }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		inventory, e := server.state.Inventory(ctx)
		if e == nil && len(inventory) == 1 && inventory[0].State == "running" {
			offers, offerErr := server.state.AgentOffers(ctx, fingerprint, time.Now().UTC())
			if offerErr == nil && len(offers) == 1 && offers[0].ExecutionID == inventory[0].ExecutionID {
				break
			}
		}
		if time.Now().After(deadline) {
			cancel()
			t.Fatal("server profile did not dispatch the registered backup")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("server shutdown did not finish")
	}
	observation, err := state.OpenInspection(ctx, cfg.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	defer observation.Close()
	inventory, err := observation.Inventory(ctx)
	if err != nil || len(inventory) != 1 || inventory[0].State != "running" {
		t.Fatalf("shutdown changed the dispatched execution: %v %+v", err, inventory)
	}
}

// A refused dispatch profile must not take over the controller state: the
// running execution keeps its identity and the database bytes stay unchanged.
func TestAgentDispatchProfileIsRefusedBeforeControllerStateTakeover(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("state platform unqualified")
	}
	cfg, _, _, _ := fixture(t)
	cfg.StateDir = filepath.Join(testsupport.TempDir(t), "controller")
	ctx := context.Background()
	store, err := state.Initialize(ctx, cfg.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for _, err := range []error{
		store.CreateSource(ctx, state.Source{ID: "source", Kind: "linux"}),
		store.CreateTarget(ctx, state.Target{ID: "repo", Kind: "local"}),
		store.CreatePolicy(ctx, state.Policy{ID: "daily", SourceID: "source", TargetID: "repo"}),
		store.Enqueue(ctx, state.Job{ID: "job", PolicyID: "daily"}),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	claim, err := store.ClaimNext(ctx, now, 1, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	db := filepath.Join(cfg.StateDir, "state.db")
	before, err := os.ReadFile(db)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ManagedIdentities = true
	cfg.AgentDispatch = &AgentDispatch{RegistryDirectory: filepath.Join(testsupport.TempDir(t), "missing"), Workers: 1, PollMillis: 1000, LeaseMillis: 60000, MaxRunMillis: 3600000}
	result, err := New(cfg)
	if result != nil {
		result.Close()
		t.Fatal("unqualified dispatch profile opened a server")
	}
	if err == nil {
		t.Fatal("unqualified dispatch profile was accepted")
	}
	after, readErr := os.ReadFile(db)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("refusing the dispatch profile changed SQLite state before rejection")
	}
	observation, err := state.OpenInspection(ctx, cfg.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	defer observation.Close()
	inventory, err := observation.Inventory(ctx)
	if err != nil || len(inventory) != 1 || inventory[0].State != "running" || inventory[0].ExecutionID != claim.ExecutionID {
		t.Fatalf("refused profile altered the running execution: %v %+v", err, inventory)
	}
}
