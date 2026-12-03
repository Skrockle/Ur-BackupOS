//go:build linux && amd64

package nativelab

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/agentbinding"
	"ur-backupos/internal/agentwire"
	"ur-backupos/internal/secrets"
	"ur-backupos/internal/server"
	"ur-backupos/internal/state"
)

// TestNativeAgentDispatchOwnerServerProcess is the native runtime proof of the
// productive agent dispatch owner inside the real private server process. The
// agent sees its work only through the production mTLS offer endpoint; the test
// never claims, binds, renews or resolves a job by hand.
//
// Covered: profiles refused before controller takeover (SQLite bytes unchanged),
// claim and bind of a registered policy, lease renewal while the execution
// lives, an unregistered policy that stays queued, a revoked agent identity that
// ends as Absent/NotStarted and is failed after three attempts, a server restart
// mid-run that fences the execution without re-offering it, and the fixed run
// ceiling that ends renewal so the execution is fenced as reconciling.
//
// Not covered, by design: the production server has no path that seals the
// repository secret for the agent and the completion owner stays refused, so
// no backup runs and no point is committed here.
func TestNativeAgentDispatchOwnerServerProcess(t *testing.T) {
	if os.Getenv("URBACKUPOS_NATIVE_AGENT_DISPATCH") != "1" {
		t.Skip("explicit native agent dispatch opt-in required")
	}
	root := newDispatchLabRoot(t)
	ctx := context.Background()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	host, _ := os.Hostname()
	t.Logf("host %s uid %d root %s", host, os.Getuid(), root)
	const (
		leaseMillis  = 3000
		maxRunMillis = 60000
	)

	// Controller state: three registered policies on disjoint sources, one
	// unregistered policy. The revoked agent's policy must never run.
	controllerDir := filepath.Join(root, "controller")
	s, e := state.Initialize(ctx, controllerDir)
	must(e)
	daily := dispatchTenant{"agent", "source", "repo", "daily", "job-daily"}
	weekly := dispatchTenant{"agent-two", "source-two", "repo-two", "weekly", "job-weekly"}
	revoked := dispatchTenant{"agent-revoked", "source-three", "repo-three", "monthly", "job-revoked"}
	other := dispatchTenant{"", "other-source", "other-repo", "other", "job-other"}
	for _, x := range []dispatchTenant{daily, weekly, revoked, other} {
		must(s.CreateSource(ctx, state.Source{ID: x.source, Kind: "linux"}))
		must(s.CreateTarget(ctx, state.Target{ID: x.repo, Kind: "local"}))
		must(s.CreatePolicy(ctx, state.Policy{ID: x.policy, SourceID: x.source, TargetID: x.repo}))
	}
	for _, x := range []dispatchTenant{daily, revoked, other} {
		must(s.Enqueue(ctx, state.Job{ID: x.job, PolicyID: x.policy}))
	}
	ca := issueNetworkCertificate(t, nil, 1100, false)
	serverCert := issueNetworkCertificate(t, &ca, 1101, true)
	admin := issueNetworkCertificate(t, &ca, 1102, false)
	roots := x509.NewCertPool()
	roots.AddCert(ca.parsed)
	agents := map[string]networkCertificate{}
	for i, x := range []dispatchTenant{daily, weekly, revoked} {
		cert := issueNetworkCertificate(t, &ca, int64(1110+i), false)
		credential, err := access.VerifyClientCertificate(cert.parsed, roots, nil, time.Now())
		must(err)
		token, err := s.InviteIdentity(ctx, access.Principal{ID: x.agent, Role: access.Agent, SourceIDs: []string{x.source}, RepositoryIDs: []string{x.repo}}, credential, time.Now().UTC())
		must(err)
		_, err = s.EnrollIdentity(ctx, token, credential, time.Now().UTC())
		must(err)
		agents[x.agent] = cert
	}
	must(s.RevokeIdentity(ctx, revoked.agent, time.Now().UTC()))
	keys := filepath.Join(root, "agent-keys")
	must(secrets.InitializeIdentity(keys))
	var registrations []agentbinding.Registration
	for _, x := range []dispatchTenant{daily, weekly, revoked} {
		registrations = append(registrations, agentbinding.Registration{AgentID: x.agent, PolicyID: x.policy, SourceID: x.source, RepositoryID: x.repo, SecretID: "repository-password", SecretVersion: 1, RecipientFile: filepath.Join(keys, "recipient.txt"), NativeRepositoryID: strings.Repeat("1", 64), NativeConfigSHA256: strings.Repeat("2", 64)})
	}
	registry := filepath.Join(root, "dispatch-registry")
	must(agentbinding.Initialize(registry, registrations))
	must(s.Close())

	write := func(name string, data []byte) string {
		t.Helper()
		p := filepath.Join(root, name)
		must(os.WriteFile(p, data, 0o600))
		return p
	}
	adminCredential, e := access.VerifyClientCertificate(admin.parsed, roots, nil, time.Now())
	must(e)
	profile := server.AgentDispatch{RegistryDirectory: registry, Workers: 3, PollMillis: 200, LeaseMillis: leaseMillis, MaxRunMillis: maxRunMillis}
	base := server.Config{
		Listen:            "127.0.0.1:0",
		CertificateFile:   write("server.crt", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: serverCert.parsed.Raw})),
		KeyFile:           write("server.key", serverCert.pem),
		ClientCAFile:      write("client-ca.crt", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ca.parsed.Raw})),
		StateDir:          controllerDir,
		ManagedIdentities: true,
		Clients:           []server.Client{{ID: "admin", Role: "administrator", Fingerprint: adminCredential.Fingerprint()}},
	}

	// B6: unqualified profiles are refused before the controller state is
	// opened; the database files stay byte-identical.
	before := dispatchStateBytes(t, controllerDir)
	refusals := map[string]func(*server.Config){
		"missing registry": func(c *server.Config) {
			p := profile
			p.RegistryDirectory = filepath.Join(root, "missing")
			c.AgentDispatch = &p
		},
		"lease out of range": func(c *server.Config) { p := profile; p.LeaseMillis = 500; c.AgentDispatch = &p },
		"run ceiling small":  func(c *server.Config) { p := profile; p.MaxRunMillis = 1000; c.AgentDispatch = &p },
		"quiet too short":    func(c *server.Config) { p := profile; p.ReconcileQuietMillis = 60000; c.AgentDispatch = &p },
		"unmanaged state":    func(c *server.Config) { p := profile; c.AgentDispatch = &p; c.ManagedIdentities = false },
	}
	for name, change := range refusals {
		cfg := base
		change(&cfg)
		started, err := server.New(cfg)
		if started != nil {
			started.Close()
		}
		if err == nil {
			t.Fatalf("%s: unqualified dispatch profile was accepted", name)
		}
		if !bytes.Equal(before, dispatchStateBytes(t, controllerDir)) {
			t.Fatalf("%s: refused profile changed the controller state", name)
		}
	}

	cfg := base
	cfg.AgentDispatch = &profile
	run := func() (*dispatchServer, time.Time) {
		t.Helper()
		started := time.Now()
		return startDispatchServer(t, cfg, roots, admin, agents), started
	}

	// Phase 1: claim, bind and renewal in the live server.
	srv, t0 := run()
	first := srv.waitOffer(t, daily, 10*time.Second)
	if first.JobID != daily.job || first.PolicyID != daily.policy || first.SourceID != daily.source || first.RepositoryID != daily.repo {
		t.Fatalf("dispatched offer does not match the registered policy: %+v", first)
	}
	srv.waitJobState(t, revoked.job, "failed", 30*time.Second)
	// Renewal: the execution keeps being offered for more than three leases.
	for time.Since(t0) < 4*leaseMillis*time.Millisecond {
		offers := srv.offers(t, daily)
		if len(offers) != 1 || offers[0].ExecutionID != first.ExecutionID {
			t.Fatalf("dispatch lease was not renewed after %s: %+v", time.Since(t0), offers)
		}
		if got := srv.jobState(t, other.job); got != "queued" {
			t.Fatalf("unregistered policy left queued: %s", got)
		}
		if status := srv.offerStatus(t, revoked); status != http.StatusUnauthorized && status != http.StatusForbidden {
			t.Fatalf("revoked agent identity reached the offer endpoint: %d", status)
		}
		time.Sleep(time.Second)
	}
	srv.stop(t)
	phase1 := dispatchInventory(t, controllerDir)
	if c := phase1[daily.job]; c.State != "running" || c.ExecutionID != first.ExecutionID || c.Attempt != 1 {
		t.Fatalf("shutdown changed the dispatched execution: %+v", c)
	}
	if c := phase1[revoked.job]; c.State != "failed" || c.Attempt != 3 {
		t.Fatalf("revoked identity was not failed after three unstarted attempts: %s attempt %d", c.State, c.Attempt)
	}
	if c := phase1[other.job]; c.State != "queued" || c.Attempt != 0 || c.ExecutionID != "" {
		t.Fatalf("unregistered policy was claimed: %s attempt %d", c.State, c.Attempt)
	}

	// Phase 2: a restart mid-run fences the execution; it is never re-bound,
	// re-offered or replaced by a new execution.
	srv, t2 := run()
	for time.Since(t2) < 3*leaseMillis*time.Millisecond {
		if offers := srv.offers(t, daily); len(offers) != 0 {
			t.Fatalf("fenced execution was offered again after restart: %+v", offers)
		}
		time.Sleep(500 * time.Millisecond)
	}
	if got := srv.jobState(t, daily.job); got != "reconciling" {
		t.Fatalf("restart did not fence the running execution: %s", got)
	}
	srv.stop(t)
	phase2 := dispatchInventory(t, controllerDir)
	if c := phase2[daily.job]; c.State != "reconciling" || c.ExecutionID != first.ExecutionID || c.Attempt != 1 {
		t.Fatalf("fenced execution changed identity or attempt: %+v", c)
	}

	// Phase 3: the run ceiling ends renewal; the execution then expires and is
	// fenced as reconciling. Enqueue through the ordinary store owner.
	s, e = state.Open(ctx, controllerDir)
	must(e)
	must(s.Enqueue(ctx, state.Job{ID: weekly.job, PolicyID: weekly.policy}))
	must(s.Close())
	srv, t3 := run()
	second := srv.waitOffer(t, weekly, 10*time.Second)
	if second.ExecutionID == first.ExecutionID || second.JobID != weekly.job {
		t.Fatalf("unexpected second dispatch: %+v", second)
	}
	ceiling := time.Duration(maxRunMillis) * time.Millisecond
	var endedAt time.Duration
	for {
		offers := srv.offers(t, weekly)
		elapsed := time.Since(t3)
		if len(offers) == 0 {
			endedAt = elapsed
			break
		}
		if offers[0].ExecutionID != second.ExecutionID {
			t.Fatalf("second execution replaced while running: %+v", offers)
		}
		if elapsed > ceiling+4*leaseMillis*time.Millisecond+10*time.Second {
			t.Fatal("run ceiling did not end the lease renewal")
		}
		time.Sleep(500 * time.Millisecond)
	}
	if endedAt < ceiling-2*time.Second {
		t.Fatalf("lease renewal ended before the run ceiling: %s", endedAt)
	}
	srv.waitJobState(t, weekly.job, "reconciling", 10*time.Second)
	for range 6 {
		if offers := srv.offers(t, weekly); len(offers) != 0 {
			t.Fatalf("expired execution was offered again: %+v", offers)
		}
		time.Sleep(500 * time.Millisecond)
	}
	srv.stop(t)
	final := dispatchInventory(t, controllerDir)
	if c := final[weekly.job]; c.State != "reconciling" || c.ExecutionID != second.ExecutionID || c.Attempt != 1 {
		t.Fatalf("expired execution changed identity or attempt: %+v", c)
	}
	if c := final[daily.job]; c.State != "reconciling" || c.ExecutionID != first.ExecutionID || c.Attempt != 1 {
		t.Fatalf("earlier fenced execution changed: %+v", c)
	}
	if c := final[other.job]; c.State != "queued" || c.Attempt != 0 {
		t.Fatalf("unregistered policy was claimed later: %+v", c)
	}
	t.Logf("dispatch owner: offer via mTLS, renewal %s, revoked identity failed after 3 unstarted attempts, restart fence, run ceiling ended renewal after %s", 4*leaseMillis*time.Millisecond, endedAt.Round(time.Millisecond))
}

func newDispatchLabRoot(t *testing.T) string {
	t.Helper()
	parent := os.Getenv("URBACKUPOS_NATIVE_LAB_PARENT")
	if !filepath.IsAbs(parent) {
		t.Fatal("absolute lab parent required")
	}
	info, e := os.Lstat(parent)
	if e != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
		t.Fatal("lab parent must be an existing private directory")
	}
	if canonical, e := filepath.EvalSymlinks(parent); e != nil || canonical != parent {
		t.Fatal("lab parent symlinks rejected")
	}
	root, e := os.MkdirTemp(parent, "agent-dispatch-")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() {
		if e := os.RemoveAll(root); e != nil {
			t.Error("owned fixture cleanup failed")
		}
	})
	return root
}

func dispatchStateBytes(t *testing.T, dir string) []byte {
	t.Helper()
	var all []byte
	for _, name := range []string{"state.db", "state.db-wal"} {
		data, e := os.ReadFile(filepath.Join(dir, name))
		if os.IsNotExist(e) && name != "state.db" {
			continue
		}
		if e != nil {
			t.Fatal(e)
		}
		all = append(append(all, name...), data...)
	}
	return all
}

func dispatchInventory(t *testing.T, dir string) map[string]state.Claim {
	t.Helper()
	inspection, e := state.OpenInspection(context.Background(), dir)
	if e != nil {
		t.Fatal(e)
	}
	defer inspection.Close()
	inventory, e := inspection.Inventory(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	out := map[string]state.Claim{}
	for _, c := range inventory {
		out[c.ID] = c
	}
	return out
}

// dispatchTenant is one agent with its own source, repository and policy.
type dispatchTenant struct{ agent, source, repo, policy, job string }

type dispatchServer struct {
	origin  string
	admin   *http.Client
	agents  map[string]*http.Client
	cancel  context.CancelFunc
	done    chan error
	stopped bool
}

func startDispatchServer(t *testing.T, cfg server.Config, roots *x509.CertPool, admin networkCertificate, agents map[string]networkCertificate) *dispatchServer {
	t.Helper()
	listener, e := net.Listen("tcp", cfg.Listen)
	if e != nil {
		t.Fatal(e)
	}
	cfg.Listen = listener.Addr().String()
	cfg.BrowserOrigin = "https://" + cfg.Listen
	frontend, e := server.New(cfg)
	if e != nil {
		listener.Close()
		t.Fatal("dispatch server open", e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &dispatchServer{origin: "https://" + cfg.Listen, cancel: cancel, done: make(chan error, 1), agents: map[string]*http.Client{}}
	go func() { s.done <- frontend.Serve(ctx, listener) }()
	client := func(cert networkCertificate) *http.Client {
		transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, Certificates: []tls.Certificate{cert.certificate}, MinVersion: tls.VersionTLS13}}
		t.Cleanup(transport.CloseIdleConnections)
		return &http.Client{Transport: transport, Timeout: 5 * time.Second}
	}
	s.admin = client(admin)
	for id, cert := range agents {
		s.agents[id] = client(cert)
	}
	t.Cleanup(func() { s.stop(t) })
	return s
}

func (s *dispatchServer) stop(t *testing.T) {
	t.Helper()
	if s.stopped {
		return
	}
	s.stopped = true
	s.cancel()
	select {
	case err := <-s.done:
		if err != nil {
			t.Error("dispatch server stop", err)
		}
	case <-time.After(12 * time.Second):
		t.Error("dispatch server did not join")
	}
}

// offers reads the agent's live work exactly like the agent client: GET over
// mTLS and the strict wire decoder bound to the agent's own source/repository.
func (s *dispatchServer) offers(t *testing.T, x dispatchTenant) []agentwire.Offer {
	t.Helper()
	response, e := s.agents[x.agent].Get(s.origin + "/api/v1/agent/offers")
	if e != nil {
		t.Fatal("agent offers mTLS", e)
	}
	raw, e := io.ReadAll(io.LimitReader(response.Body, agentwire.MaxOffersBytes+1))
	response.Body.Close()
	if e != nil || response.StatusCode != http.StatusOK {
		t.Fatalf("agent offers status %d", response.StatusCode)
	}
	offers, e := agentwire.DecodeOffers(raw, agentwire.Binding{SourceID: x.source, RepositoryID: x.repo, PolicyIDs: []string{x.policy}}, time.Now().UTC())
	if e != nil {
		t.Fatal("agent offers rejected by the wire decoder")
	}
	return offers
}

// offerStatus returns only the HTTP status of an agent offer request.
func (s *dispatchServer) offerStatus(t *testing.T, x dispatchTenant) int {
	t.Helper()
	response, e := s.agents[x.agent].Get(s.origin + "/api/v1/agent/offers")
	if e != nil {
		t.Fatal("agent offers mTLS", e)
	}
	io.Copy(io.Discard, io.LimitReader(response.Body, 8192))
	response.Body.Close()
	return response.StatusCode
}

func (s *dispatchServer) waitOffer(t *testing.T, x dispatchTenant, limit time.Duration) agentwire.Offer {
	t.Helper()
	deadline := time.Now().Add(limit)
	for time.Now().Before(deadline) {
		if offers := s.offers(t, x); len(offers) == 1 {
			return offers[0]
		} else if len(offers) > 1 {
			t.Fatalf("more than one offer for %s", x.agent)
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("registered policy %s was not dispatched", x.policy)
	return agentwire.Offer{}
}

func (s *dispatchServer) jobState(t *testing.T, id string) string {
	t.Helper()
	response, e := s.admin.Get(s.origin + "/api/v1/jobs/" + id)
	if e != nil {
		t.Fatal("job status mTLS", e)
	}
	raw, e := io.ReadAll(io.LimitReader(response.Body, 8192))
	response.Body.Close()
	var job state.Job
	if e != nil || response.StatusCode != http.StatusOK || json.Unmarshal(raw, &job) != nil {
		t.Fatalf("job status %s unavailable: %d", id, response.StatusCode)
	}
	return job.State
}

func (s *dispatchServer) waitJobState(t *testing.T, id, want string, limit time.Duration) {
	t.Helper()
	deadline := time.Now().Add(limit)
	for time.Now().Before(deadline) {
		if s.jobState(t, id) == want {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("job %s did not reach %s (now %s)", id, want, s.jobState(t, id))
}
