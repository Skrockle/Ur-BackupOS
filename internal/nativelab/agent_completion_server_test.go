//go:build linux && amd64

package nativelab

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/agentbinding"
	"ur-backupos/internal/agentclient"
	"ur-backupos/internal/agentrun"
	"ur-backupos/internal/agentwire"
	"ur-backupos/internal/pki"
	native "ur-backupos/internal/restic"
	"ur-backupos/internal/secrets"
	"ur-backupos/internal/server"
	"ur-backupos/internal/state"
)

// TestNativeAgentCompletionServerProcessCommitsManifestRun is the native
// runtime proof of the lifted agent-completion quarantine. One in-process
// production server (managed identities, agent dispatch with grant delivery,
// agent completion profile) is the only owner on the controller side: it
// claims and binds the job, delivers the sealed repository password, verifies
// the repository and resolves the job. The agent uses the production mTLS
// client and the pinned launcher with the manifest opt-in. The test never
// claims, binds, grants, verifies or resolves anything by hand and only reads
// the durable result.
func TestNativeAgentCompletionServerProcessCommitsManifestRun(t *testing.T) {
	testServerCompletion(t, true, nil)
}

// TestNativeAgentCompletionServerProcessRefusesRunWithoutManifest is the
// negative control: the same chain without the manifest opt-in produces a
// valid data point, but the server never commits it.
func TestNativeAgentCompletionServerProcessRefusesRunWithoutManifest(t *testing.T) {
	testServerCompletion(t, false, nil)
}

// TestNativeAgentCompletionServerProcessUeberDieApplianceInRustFS runs the same
// chain with the repository in RustFS. The agent only reaches it through the
// server's mTLS repository route; it holds neither an S3 key nor a RustFS
// address. The server verifies the point over S3 and commits it.
func TestNativeAgentCompletionServerProcessUeberDieApplianceInRustFS(t *testing.T) {
	env := newS3AdapterlaufEnv(t)
	s3EnsureBucket(t, env)
	testServerCompletion(t, true, &env)
}

func testServerCompletion(t *testing.T, manifest bool, pool *s3AdapterlaufEnv) {
	targetKind := "local"
	if pool != nil {
		targetKind = "s3"
	}
	f := newSourceLauncher(t)
	ctx := context.Background()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	// Marker evidence: the detector recognizes this run's synthetic password
	// first, then the whole server-owned chain stays inside the journal window.
	markerControls(t, f.l.password)
	stopJournal := startJournalMarkerCheck(t, f.l.password)
	hostStart := time.Now()
	root := f.l.root
	controllerDir := filepath.Join(root, "srv-controller")
	s, e := state.Initialize(ctx, controllerDir)
	must(e)
	for _, e := range []error{s.CreateSource(ctx, state.Source{ID: "source", Kind: "linux"}), s.CreateTarget(ctx, state.Target{ID: "repo", Kind: targetKind}), s.CreatePolicy(ctx, state.Policy{ID: "daily", SourceID: "source", TargetID: "repo"}), s.Enqueue(ctx, state.Job{ID: "job", PolicyID: "daily"})} {
		must(e)
	}
	serverKeys, agentKeys := filepath.Join(root, "srv-vault-keys"), filepath.Join(root, "srv-agent-keys")
	must(secrets.InitializeIdentity(serverKeys))
	must(secrets.InitializeIdentity(agentKeys))
	must(s.InitializeVault(ctx, state.LocalVaultCaller(), filepath.Join(serverKeys, "recipient.txt")))
	must(s.PutVaultSecret(ctx, state.LocalVaultCaller(), state.VaultSecret{ID: "repository-password", SourceID: "source", RepositoryID: "repo", Purpose: "restic-password"}, 0, bytes.TrimSpace(f.l.password)))

	// Agent identity from the production PKI; server and admin certificates
	// from a separate synthetic CA. The server trusts both client CAs.
	transportKeys, agentCA, request, issued := filepath.Join(root, "srv-transport-keys"), filepath.Join(root, "srv-agent-ca"), filepath.Join(root, "srv-request"), filepath.Join(root, "srv-issued")
	must(secrets.InitializeIdentity(transportKeys))
	identityFile, recipientFile := filepath.Join(transportKeys, "identity.txt"), filepath.Join(transportKeys, "recipient.txt")
	must(pki.InitializeAuthority(agentCA, recipientFile))
	must(pki.CreateRequest(request, recipientFile))
	must(pki.Issue(agentCA, identityFile, filepath.Join(request, "request.pem"), issued))
	agentCAPEM, e := os.ReadFile(filepath.Join(agentCA, "ca.pem"))
	must(e)
	agentRoots := x509.NewCertPool()
	if !agentRoots.AppendCertsFromPEM(agentCAPEM) {
		t.Fatal("invalid agent CA")
	}
	agentCertPEM, e := os.ReadFile(filepath.Join(issued, "certificate.pem"))
	must(e)
	block, _ := pem.Decode(agentCertPEM)
	if block == nil {
		t.Fatal("issued agent certificate unreadable")
	}
	agentCert, e := x509.ParseCertificate(block.Bytes)
	must(e)
	credential, e := access.VerifyClientCertificate(agentCert, agentRoots, nil, time.Now())
	must(e)
	token, e := s.InviteIdentity(ctx, access.Principal{ID: "agent", Role: access.Agent, SourceIDs: []string{"source"}, RepositoryIDs: []string{"repo"}}, credential, time.Now().UTC())
	must(e)
	_, e = s.EnrollIdentity(ctx, token, credential, time.Now().UTC())
	must(e)
	serverCA := issueNetworkCertificate(t, nil, 1200, false)
	serverCert := issueNetworkCertificate(t, &serverCA, 1201, true)
	admin := issueNetworkCertificate(t, &serverCA, 1202, false)
	serverRoots := x509.NewCertPool()
	serverRoots.AddCert(serverCA.parsed)
	adminCredential, e := access.VerifyClientCertificate(admin.parsed, serverRoots, nil, time.Now())
	must(e)
	serverCAPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: serverCA.parsed.Raw})

	var nativeConfig struct {
		ID string `json:"id"`
	}
	must(json.Unmarshal(f.l.run(t, 0, "cat", "config"), &nativeConfig))
	rawConfig, e := os.ReadFile(filepath.Join(f.l.repo, "config"))
	must(e)
	digestRaw := sha256.Sum256(rawConfig)
	configDigest := hex.EncodeToString(digestRaw[:])
	completionBinding := native.Binding{PolicyID: "daily", SourceID: "source", RepositoryID: "repo", NativeRepositoryID: nativeConfig.ID, NativeConfigSHA256: configDigest, SourcePath: f.plan.Profile.Root, RepositoryPath: f.l.repo, Password: state.VaultReference{ID: "repository-password", Version: 1}}
	repository := func(args ...string) []byte { return f.l.run(t, 0, args...) }
	if pool != nil {
		prefix := objectRepoPrefix(t)
		uploadRepository(t, *pool, f.l.repo, prefix)
		for id, secret := range map[string][2]string{"pool-access": {"s3-access-key", pool.access}, "pool-secret": {"s3-secret-key", pool.secret}} {
			must(s.PutVaultSecret(ctx, state.LocalVaultCaller(), state.VaultSecret{ID: id, SourceID: "source", RepositoryID: "repo", Purpose: secret[0]}, 0, []byte(secret[1])))
		}
		completionBinding.RepositoryPath, completionBinding.RepositoryKind = "", "s3"
		completionBinding.Endpoint, completionBinding.CACertPath, completionBinding.Bucket, completionBinding.Prefix = pool.endpoint, pool.caPath, pool.bucket, prefix
		completionBinding.S3AccessKey = &state.VaultReference{ID: "pool-access", Version: 1}
		completionBinding.S3SecretKey = &state.VaultReference{ID: "pool-secret", Version: 1}
		direct := "s3:" + pool.endpoint + "/" + pool.bucket + "/" + prefix
		repository = func(args ...string) []byte { return s3ResticRun(t, *pool, f.l, direct, args...) }
		must(os.RemoveAll(f.l.repo))
		must(os.Mkdir(f.l.repo, 0o700))
	}
	registry := filepath.Join(root, "srv-registry")
	must(agentbinding.Initialize(registry, []agentbinding.Registration{{AgentID: "agent", PolicyID: "daily", SourceID: "source", RepositoryID: "repo", SecretID: "repository-password", SecretVersion: 1, RecipientFile: filepath.Join(agentKeys, "recipient.txt"), NativeRepositoryID: nativeConfig.ID, NativeConfigSHA256: configDigest}}))
	audit, e := s.AuditStatus(ctx)
	must(e)
	must(s.Close())

	completionRuntime := filepath.Join(root, "srv-completion-runtime")
	must(os.Mkdir(completionRuntime, 0o700))
	must(os.Mkdir(filepath.Join(completionRuntime, "tmp"), 0o700))
	write := func(name string, data []byte) string {
		t.Helper()
		p := filepath.Join(root, name)
		must(os.WriteFile(p, data, 0o600))
		return p
	}
	clientCA := write("srv-client-ca.crt", append(append([]byte(nil), agentCAPEM...), serverCAPEM...))
	cfg := server.Config{
		Listen:            "127.0.0.1:0",
		CertificateFile:   write("srv-server.crt", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: serverCert.parsed.Raw})),
		KeyFile:           write("srv-server.key", serverCert.pem),
		ClientCAFile:      clientCA,
		StateDir:          controllerDir,
		ManagedIdentities: true,
		Clients:           []server.Client{{ID: "admin", Role: "administrator", Fingerprint: adminCredential.Fingerprint()}},
		AgentDispatch:     &server.AgentDispatch{RegistryDirectory: registry, Workers: 1, PollMillis: 200, LeaseMillis: 5000, MaxRunMillis: 120000, VaultIdentity: filepath.Join(serverKeys, "identity.txt")},
		AgentCompletion: &server.AgentCompletionJobs{
			Binary:           f.l.bin,
			RuntimeDirectory: completionRuntime,
			VaultIdentity:    filepath.Join(serverKeys, "identity.txt"),
			Bindings:         []native.Binding{completionBinding},
			PollMillis:       200,
			OperationMillis:  60000,
			LeaseMillis:      30000,
		},
	}
	listener, e := net.Listen("tcp", cfg.Listen)
	must(e)
	cfg.Listen = listener.Addr().String()
	cfg.BrowserOrigin = "https://" + cfg.Listen
	frontend, e := server.New(cfg)
	if e != nil {
		listener.Close()
		t.Fatal("production server with completion profile did not start", e)
	}
	serveCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- frontend.Serve(serveCtx, listener) }()
	stopped := false
	stop := func() {
		if stopped {
			return
		}
		stopped = true
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error("server stop", err)
			}
		case <-time.After(15 * time.Second):
			t.Error("server did not join")
		}
	}
	t.Cleanup(stop)

	client, e := agentclient.New(agentclient.Config{ControllerURL: "https://" + cfg.Listen, ServerCAFile: write("srv-server-ca.pem", serverCAPEM), ClientCAFile: filepath.Join(agentCA, "ca.pem"), RequestDirectory: request, IdentityFile: identityFile, CertificateFile: filepath.Join(issued, "certificate.pem"), Binding: agentwire.Binding{SourceID: "source", RepositoryID: "repo", PolicyIDs: []string{"daily"}}})
	must(e)
	t.Cleanup(client.Close)
	agentIdentity, e := secrets.ReadIdentity(filepath.Join(agentKeys, "identity.txt"))
	must(e)
	// The fixture guard must release the launcher runtime before the pinned start.
	must(f.guard.Close())
	launcher := agentrun.NativeLauncher{
		LauncherPath:   os.Getenv("URBACKUPOS_NATIVE_SOURCE_EXEC_BIN"),
		LauncherSHA256: os.Getenv("URBACKUPOS_NATIVE_SOURCE_EXEC_SHA256"),
		EnginePath:     f.l.bin,
		ProfileDir:     f.profileDir,
		Protected:      []string{f.l.repo, f.directory, os.Getenv("URBACKUPOS_NATIVE_SOURCE_EXEC_BIN"), f.l.bin},
		RepositoryPath: f.l.repo,
		RuntimeDir:     f.directory,
	}
	if pool != nil {
		launcher.Remote, launcher.RemoteConfigSHA256 = client.Repository(), configDigest
	}
	runner, e := agentrun.New(agentrun.Config{
		Poll: client.Poll,
		Watch: func(ctx context.Context, o agentwire.Offer, maximum time.Duration) (agentrun.Observation, error) {
			return client.Watch(ctx, o, maximum)
		},
		Report:             client.Report,
		Grant:              func(o agentwire.Offer) ([]byte, error) { return client.Grant(ctx, o) },
		Launcher:           launcher,
		AgentID:            "agent",
		Identity:           agentIdentity,
		Instance:           audit.Instance,
		Binding:            agentwire.Binding{SourceID: "source", RepositoryID: "repo", PolicyIDs: []string{"daily"}},
		NativeRepositoryID: nativeConfig.ID,
		NativeConfigSHA256: configDigest,
		MaximumMillis:      100000,
		WatchMaximum:       60 * time.Second,
		Manifest:           manifest,
	})
	must(e)

	// The server owns dispatch: the offer appears without any manual claim.
	var offer agentwire.Offer
	deadline := time.Now().Add(20 * time.Second)
	for {
		offers, err := client.Poll(ctx)
		if err == nil && len(offers) == 1 {
			offer = offers[0]
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("server did not dispatch the registered policy", err)
		}
		time.Sleep(300 * time.Millisecond)
	}
	if offer.JobID != "job" || offer.PolicyID != "daily" {
		t.Fatalf("unexpected offer %+v", offer)
	}
	must(runner.Execute(ctx, offer))

	// The server completion owner alone commits the job.
	adminClient := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: serverRoots, Certificates: []tls.Certificate{admin.certificate}, MinVersion: tls.VersionTLS13}}}
	t.Cleanup(adminClient.CloseIdleConnections)
	jobState := func() string {
		response, err := adminClient.Get("https://" + cfg.Listen + "/api/v1/jobs/job")
		if err != nil {
			return "unavailable"
		}
		defer response.Body.Close()
		var job state.Job
		if response.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(response.Body, 8192)).Decode(&job) != nil {
			return "unavailable"
		}
		return job.State
	}
	if !manifest {
		time.Sleep(10 * time.Second)
		if got := jobState(); got == "succeeded" || got == "unavailable" {
			t.Fatal("server committed a run without launcher manifest evidence:", got)
		}
		stop()
		c := dispatchInventory(t, controllerDir)["job"]
		if c.State == "succeeded" || c.Reference != "" || c.ExecutionID != offer.ExecutionID {
			t.Fatalf("run without manifest changed the claim: %+v", c)
		}
		var all []snapshot
		must(json.Unmarshal(f.l.run(t, 0, "snapshots"), &all))
		if len(dataPoints(all)) != 1 || len(all) != 1 {
			t.Fatal("unexpected snapshots for the run without manifest", len(all))
		}
		t.Logf("run without manifest stays uncommitted (%s)", c.State)
		return
	}
	deadline = time.Now().Add(60 * time.Second)
	for jobState() != "succeeded" {
		if time.Now().After(deadline) {
			t.Fatalf("server completion owner did not commit the job: %s", jobState())
		}
		time.Sleep(500 * time.Millisecond)
	}
	if got := jobState(); got != "succeeded" {
		t.Fatal("job state regressed", got)
	}
	stop()
	final := dispatchInventory(t, controllerDir)["job"]
	var points []snapshot
	must(json.Unmarshal(repository("snapshots"), &points))
	data := dataPoints(points)
	if len(data) != 1 || len(points) != 2 || final.Reference != data[0].ID || final.ExecutionID != offer.ExecutionID {
		t.Fatalf("committed reference does not match the single data point: %+v data=%d all=%d", final, len(data), len(points))
	}
	// The engine's own summary of the point is what the job shows.
	var measured []struct {
		ID      string
		Summary struct {
			Total int64 `json:"total_bytes_processed"`
			Added int64 `json:"data_added_packed"`
			Files int64 `json:"total_files_processed"`
		}
	}
	must(json.Unmarshal(repository("snapshots"), &measured))
	inspection, e := state.OpenInspection(ctx, controllerDir)
	must(e)
	stored, e := inspection.Snapshot(ctx)
	inspection.Close()
	must(e)
	for _, point := range measured {
		if point.ID != final.Reference {
			continue
		}
		got := stored.Jobs[0].Stats
		if !got.Known() || got.Files == 0 || got.TotalBytes != point.Summary.Total || got.AddedBytes != point.Summary.Added || got.Files != point.Summary.Files {
			t.Fatalf("job shows %+v, engine measured %+v", got, point.Summary)
		}
		t.Logf("measured: %+v", got)
	}
	if pool != nil {
		if left, e := os.ReadDir(f.l.repo); e != nil || len(left) != 0 {
			t.Fatal("repository data or channel left on the computer", e, left)
		}
		target := filepath.Join(root, "srv-restored")
		repository("restore", data[0].ID+":"+f.plan.Profile.Root, "--target", target, "--verify")
		for name, want := range map[string]string{"kept.txt": "synthetic-kept", "cache-copy/kept.txt": "synthetic-not-prefix-excluded"} {
			if got, e := os.ReadFile(filepath.Join(target, name)); e != nil || string(got) != want {
				t.Fatal("restored content differs", name, e)
			}
		}
		if _, e := os.Lstat(filepath.Join(target, "cache/private.txt")); !os.IsNotExist(e) {
			t.Fatal("excluded file reached the pool", e)
		}
		if locks := bytes.TrimSpace(repository("list", "locks")); len(locks) != 0 {
			t.Fatal("native locks after server commit")
		}
	} else if entries, e := os.ReadDir(filepath.Join(f.l.repo, "locks")); e != nil || len(entries) != 0 {
		t.Fatal("native locks after server commit", e, entries)
	}
	repository("check", "--read-data")
	files, size := scanTreeForMarker(t, root, f.l.password, 24)
	stopJournal()
	scanHostJournalWindow(t, hostStart, time.Now(), f.l.password, os.Getenv("URBACKUPOS_NATIVE_JOURNAL_UNIT"))
	t.Logf("production server (dispatch+grant+completion) committed %s from agent manifest run; %d state files (%d bytes) marker-free", final.Reference[:12], files, size)
}
