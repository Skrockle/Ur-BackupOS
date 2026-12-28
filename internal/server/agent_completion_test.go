package server

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"ur-backupos/internal/access"
	"ur-backupos/internal/agentwire"
	native "ur-backupos/internal/restic"
	"ur-backupos/internal/state"
	"ur-backupos/internal/testsupport"
)

func TestAgentCompletionBoundsRejectUnboundedConfig(t *testing.T) {
	valid := AgentCompletionJobs{Binary: "/bin/restic", VaultIdentity: "/keys/identity.txt", Bindings: []native.Binding{{PolicyID: "daily"}}, PollMillis: 1000, OperationMillis: 1000, LeaseMillis: 1000}
	if !validAgentCompletionLimits(valid) {
		t.Fatal("bounded config rejected")
	}
	for _, change := range []func(*AgentCompletionJobs){
		func(c *AgentCompletionJobs) { c.Bindings = nil },
		func(c *AgentCompletionJobs) { c.PollMillis = 99 },
		func(c *AgentCompletionJobs) { c.PollMillis = 1 << 40 },
		func(c *AgentCompletionJobs) { c.OperationMillis = 0 },
		func(c *AgentCompletionJobs) { c.OperationMillis = 1 << 62 },
		func(c *AgentCompletionJobs) { c.LeaseMillis = 999 },
		func(c *AgentCompletionJobs) { c.LeaseMillis = 600001 },
	} {
		c := valid
		change(&c)
		if validAgentCompletionLimits(c) {
			t.Fatal("unbounded config accepted")
		}
	}
}

func TestAgentCompletionRejectsServerTrustInsideRepositoryRoot(t *testing.T) {
	base := testsupport.TempDir(t)
	dir := func(name string) string {
		p := filepath.Join(base, name)
		if err := os.Mkdir(p, 0700); err != nil {
			t.Fatal(err)
		}
		return p
	}
	trust := dir("trust")
	file := func(name string) string {
		p := filepath.Join(trust, name)
		if err := os.WriteFile(p, []byte("synthetic"), 0600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	cfg := Config{CertificateFile: file("cert"), KeyFile: file("key"), ClientCAFile: file("ca"), AuditWitnessFile: file("witness")}
	c := AgentCompletionJobs{RuntimeDirectory: dir("runtime"), Bindings: []native.Binding{{PolicyID: "daily", RepositoryPath: dir("repo")}}}
	if err := protectAgentCompletion(cfg, c, nil, nil); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"cert", "key", "ca", "witness"} {
		copy := c
		copy.Bindings = append([]native.Binding(nil), c.Bindings...)
		copy.Bindings[0].RepositoryPath = trust
		if err := protectAgentCompletion(cfg, copy, nil, nil); err == nil {
			t.Fatal(name, "trust exposed to completion verification")
		}
	}
	runtime := c
	runtime.RuntimeDirectory = trust
	if err := protectAgentCompletion(cfg, runtime, nil, nil); err == nil {
		t.Fatal("server trust exposed to the verification runtime")
	}
	// A noncanonical or missing repository path is never accepted.
	c.Bindings[0].RepositoryPath = filepath.Join(base, "missing-repo")
	if err := protectAgentCompletion(cfg, c, nil, nil); err == nil {
		t.Fatal("missing repository accepted")
	}
}

func TestAgentCompletionConstructorGating(t *testing.T) {
	if service, err := newAgentCompletion(Config{}, nil, nil, false); service != nil || err != nil {
		t.Fatal("nil config constructed a service", err)
	}
	store := modelJobStore(t)
	cfg := Config{AgentCompletion: &AgentCompletionJobs{PollMillis: 1000, OperationMillis: 1000, LeaseMillis: 1000, Bindings: []native.Binding{{PolicyID: "daily"}}}}
	if _, err := newAgentCompletion(cfg, nil, nil, false); err == nil {
		t.Fatal("missing state constructed a service")
	}
	if _, err := newAgentCompletion(cfg, store, nil, false); err == nil {
		t.Fatal("unmanaged identities constructed a service")
	}
	managed := cfg
	managed.ManagedIdentities = true
	if _, err := newAgentCompletion(managed, store, nil, true); err == nil {
		t.Fatal("recovery administration constructed a service")
	}
	invalid := managed
	invalid.AgentCompletion = &AgentCompletionJobs{PollMillis: 1, OperationMillis: 1, LeaseMillis: 1, Bindings: []native.Binding{{PolicyID: "daily"}}}
	if _, err := newAgentCompletion(invalid, store, nil, false); err == nil {
		t.Fatal("unbounded limits constructed a service")
	}
}

type fakeCompletionVerifier struct {
	closed   bool
	mu       sync.Mutex
	calls    int
	verified map[string]native.VerifiedAgentSnapshot
	err      error
}

// withManifest wraps a data point observation with a synthetic manifest point.
func withManifest(data native.VerifiedAgentSnapshot) native.VerifiedAgentManifest {
	return native.VerifiedAgentManifest{Data: data, Manifest: native.VerifiedAgentSnapshot{SnapshotID: strings.Repeat("c", 64), SnapshotDigest: strings.Repeat("b", 64)}, Entries: 3}
}

func (f *fakeCompletionVerifier) VerifyCompletion(ctx context.Context, c state.Claim, closed bool) (native.VerifiedAgentManifest, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.closed = closed
	if f.err != nil {
		return native.VerifiedAgentManifest{}, f.err
	}
	if verified, ok := f.verified[c.ExecutionID]; ok {
		return withManifest(verified), nil
	}
	return native.VerifiedAgentManifest{}, native.ErrUncertain
}

func (f *fakeCompletionVerifier) Close() error { return nil }

func (f *fakeCompletionVerifier) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func agentCompletionFixture(t *testing.T) (*state.Store, state.Claim, string) {
	store := modelJobStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	for _, e := range []error{
		store.CreateSource(ctx, state.Source{ID: "source", Kind: "linux"}),
		store.CreateTarget(ctx, state.Target{ID: "repo", Kind: "local"}),
		store.CreatePolicy(ctx, state.Policy{ID: "daily", SourceID: "source", TargetID: "repo"}),
		store.Enqueue(ctx, state.Job{ID: "job", PolicyID: "daily"}),
	} {
		if e != nil {
			t.Fatal(e)
		}
	}
	ca := issue(t, nil, 60, x509.ExtKeyUsageAny, false)
	client := issue(t, &ca, 61, x509.ExtKeyUsageClientAuth, false)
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
	claim, err := store.ClaimNext(ctx, now, 1, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.BindAgentDispatch(ctx, claim, "agent", now); err != nil {
		t.Fatal(err)
	}
	return store, claim, credential.Fingerprint()
}

func agentCompletionJobState(t *testing.T, store *state.Store, id string) state.Job {
	t.Helper()
	snapshot, err := store.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, job := range snapshot.Jobs {
		if job.ID == id {
			return job
		}
	}
	t.Fatal("job missing from durable snapshot")
	return state.Job{}
}

// A queued second job on the same policy can only start when the first
// execution released its resource locks.
func agentCompletionSecondClaim(t *testing.T, store *state.Store) error {
	t.Helper()
	ctx := context.Background()
	if err := store.Enqueue(ctx, state.Job{ID: "job-second", PolicyID: "daily"}); err != nil {
		t.Fatal(err)
	}
	_, err := store.ClaimNext(ctx, time.Now().UTC(), 2, time.Minute)
	return err
}

func recordTerminalEnded(t *testing.T, store *state.Store, fingerprint string, claim state.Claim, sequence uint64) {
	t.Helper()
	report := agentwire.Status{ProtocolVersion: agentwire.Version, JobID: claim.ID, ExecutionID: claim.ExecutionID, Sequence: sequence, Phase: "ended"}
	data, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.RecordAgentStatus(context.Background(), fingerprint, data, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
}

func TestAgentCompletionServiceResolvesVerifiedAgentJob(t *testing.T) {
	store, claim, fingerprint := agentCompletionFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	recordTerminalEnded(t, store, fingerprint, claim, 1)
	snapshotID := strings.Repeat("d", 64)
	stats := state.BackupStats{StartedAt: 1798333200, EndedAt: 1798334070, TotalBytes: 5000, AddedBytes: 700, Files: 3}
	verifier := &fakeCompletionVerifier{verified: map[string]native.VerifiedAgentSnapshot{claim.ExecutionID: {SnapshotID: snapshotID, SnapshotDigest: strings.Repeat("e", 64), Stats: stats}}}
	service := &agentCompletionService{verifier: verifier, store: store, poll: 5 * time.Millisecond, operation: 2 * time.Second, lease: time.Second}
	if err := service.start(ctx); err != nil {
		t.Fatal(err)
	}
	until := time.Now().Add(5 * time.Second)
	completed := false
	for time.Now().Before(until) {
		if agentCompletionJobState(t, store, claim.ID).State == "succeeded" {
			completed = true
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	if !completed {
		t.Fatal("verified agent job was not resolved")
	}
	inventory, err := store.Inventory(ctx)
	if err != nil || len(inventory) != 1 || inventory[0].State != "succeeded" || inventory[0].Reference != snapshotID {
		t.Fatal("commit reference is not the verified snapshot", err, inventory)
	}
	if got := agentCompletionJobState(t, store, claim.ID).Stats; got != stats {
		t.Fatalf("measured values lost: %+v", got)
	}
	// The verified commit released the resource locks.
	if err := agentCompletionSecondClaim(t, store); err != nil {
		t.Fatal("verified commit did not release job locks", err)
	}
	// Reconciliation after success never mints a second receipt.
	time.Sleep(20 * time.Millisecond)
	if n := verifier.count(); n != 1 {
		t.Fatal("resolved execution verified again", n)
	}
	if err := service.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestAgentCompletionServiceLeavesClaimFencedOnUnclearEvidence(t *testing.T) {
	store, claim, fingerprint := agentCompletionFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	recordTerminalEnded(t, store, fingerprint, claim, 1)
	verifier := &fakeCompletionVerifier{err: native.ErrUncertain}
	service := &agentCompletionService{verifier: verifier, store: store, poll: 5 * time.Millisecond, operation: 2 * time.Second, lease: time.Second}
	if err := service.start(ctx); err != nil {
		t.Fatal(err)
	}
	// The service loop polls every 5 ms; wait for the expected verification
	// attempt instead of a fixed sleep. A fixed 30 ms window failed on an
	// otherwise green run under the race detector and parallel package tests.
	until := time.Now().Add(5 * time.Second)
	for verifier.count() == 0 && time.Now().Before(until) {
		time.Sleep(time.Millisecond)
	}
	if err := service.Close(); err != nil {
		t.Fatal(err)
	}
	if n := verifier.count(); n == 0 {
		t.Fatal("verification never attempted")
	}
	job := agentCompletionJobState(t, store, claim.ID)
	if job.State != "running" {
		t.Fatal("unclear evidence released the claim", job.State)
	}
	inventory, err := store.Inventory(ctx)
	if err != nil || len(inventory) != 1 || inventory[0].Reference != "" {
		t.Fatal("unclear evidence minted a reference", err, inventory)
	}
	// Held locks fence the resource: a second job on the same policy stays queued.
	if err := agentCompletionSecondClaim(t, store); err == nil {
		t.Fatal("unclear evidence released resource locks")
	}
}

func TestAgentCompletionServiceFencesOnStaleClaimWithoutResolve(t *testing.T) {
	store, claim, _ := agentCompletionFixture(t)
	ctx := context.Background()
	// The claim lost its lease between enumeration and verification: the
	// verified snapshot identity must never be committed against a stale claim.
	stale := claim
	stale.Token = ""
	verifier := &fakeCompletionVerifier{verified: map[string]native.VerifiedAgentSnapshot{claim.ExecutionID: {SnapshotID: strings.Repeat("d", 64), SnapshotDigest: strings.Repeat("e", 64)}}}
	service := &agentCompletionService{verifier: verifier, store: store, poll: time.Hour, operation: 2 * time.Second, lease: time.Second}
	service.complete(ctx, state.AgentCompletionCandidate{Claim: stale, Identity: "agent"})
	job := agentCompletionJobState(t, store, claim.ID)
	if job.State != "running" {
		t.Fatal("stale claim adopted a commit", job.State)
	}
	inventory, err := store.Inventory(ctx)
	if err != nil || len(inventory) != 1 || inventory[0].Reference != "" {
		t.Fatal("stale claim minted a reference", err, inventory)
	}
	if err := agentCompletionSecondClaim(t, store); err == nil {
		t.Fatal("stale claim released resource locks")
	}
	if err := service.Close(); err != nil {
		t.Fatal(err)
	}
}

// lateFailedCompletionVerifier records the agent's failure observation while the
// completion owner is already verifying, exactly like the productive client
// reporting exit 3 between candidate enumeration and resolve.
type lateFailedCompletionVerifier struct {
	store       *state.Store
	fingerprint string
	claim       state.Claim
	snapshot    string
}

func (v *lateFailedCompletionVerifier) VerifyCompletion(ctx context.Context, c state.Claim, closed bool) (native.VerifiedAgentManifest, error) {
	report := agentwire.Status{ProtocolVersion: agentwire.Version, JobID: c.ID, ExecutionID: c.ExecutionID, Sequence: 2, Phase: "failed", ErrorCode: "native_failure"}
	data, err := json.Marshal(report)
	if err != nil {
		return native.VerifiedAgentManifest{}, native.ErrProtocol
	}
	if err = v.store.RecordAgentStatus(ctx, v.fingerprint, data, time.Now().UTC()); err != nil {
		return native.VerifiedAgentManifest{}, native.ErrUncertain
	}
	return withManifest(native.VerifiedAgentSnapshot{SnapshotID: v.snapshot, SnapshotDigest: strings.Repeat("e", 64)}), nil
}

func (v *lateFailedCompletionVerifier) Close() error { return nil }

func TestAgentCompletionServiceRefusesCommitAfterLateFailedReport(t *testing.T) {
	store, claim, fingerprint := agentCompletionFixture(t)
	ctx := context.Background()
	snapshotID := strings.Repeat("d", 64)
	verifier := &lateFailedCompletionVerifier{store: store, fingerprint: fingerprint, claim: claim, snapshot: snapshotID}
	service := &agentCompletionService{verifier: verifier, store: store, poll: time.Hour, operation: 2 * time.Second, lease: time.Second}
	recordTerminalEnded(t, store, fingerprint, claim, 1)
	candidates, err := store.AgentCompletionCandidates(ctx, time.Now().UTC())
	if err != nil || len(candidates) != 1 {
		t.Fatal("held dispatch not enumerated", err, candidates)
	}
	service.complete(ctx, candidates[0])
	job := agentCompletionJobState(t, store, claim.ID)
	if job.State != "running" {
		t.Fatal("late failed observation still committed the agent job", job.State)
	}
	inventory, err := store.Inventory(ctx)
	if err != nil || len(inventory) != 1 || inventory[0].Reference != "" {
		t.Fatal("late failed observation minted a commit reference", err, inventory)
	}
	if err := agentCompletionSecondClaim(t, store); err == nil {
		t.Fatal("late failed observation released resource locks")
	}
	if err := service.Close(); err != nil {
		t.Fatal(err)
	}
}

// The completion of a held plan waits: its startup check may be reading.
func TestAgentCompletionWaitsForTheStartupCheck(t *testing.T) {
	store, claim, fingerprint := agentCompletionFixture(t)
	recordTerminalEnded(t, store, fingerprint, claim, 1)
	verifier := &fakeCompletionVerifier{verified: map[string]native.VerifiedAgentSnapshot{claim.ExecutionID: {SnapshotID: strings.Repeat("d", 64), SnapshotDigest: strings.Repeat("e", 64)}}}
	held := true
	service := &agentCompletionService{verifier: verifier, store: store, poll: time.Hour, operation: 2 * time.Second, lease: time.Second, held: func(policy string) bool { return held && policy == claim.PolicyID }}
	for _, want := range []string{"running", "succeeded"} {
		if err := service.pass(context.Background()); err != nil {
			t.Fatal(err)
		}
		if job := agentCompletionJobState(t, store, claim.ID); job.State != want {
			t.Fatal(job.State, "want", want)
		}
		held = false
	}
}
