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
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/agentbinding"
	"ur-backupos/internal/agentrun"
	"ur-backupos/internal/agentwire"
	"ur-backupos/internal/load"
	native "ur-backupos/internal/restic"
	"ur-backupos/internal/restorebinding"
	"ur-backupos/internal/secrets"
	"ur-backupos/internal/server"
	"ur-backupos/internal/state"

	"golang.org/x/sys/unix"
)

// TestNativeAgentPointProductRestore proves the product restore of a point the
// network agent produced: the full agent chain runs to the commit by the
// independent server-side completion owner, the original source is removed,
// and a server started with a restore-only LocalJobs binding restores the point
// through /api/v1/restores (preview + create). A queued backup job of the same
// agent policy must stay unclaimed by the local runner.
func TestNativeAgentPointProductRestore(t *testing.T) { runAgentPointProductRestore(t, nil, false) }

// TestNativeAgentPointProductRestoreAusRustFS moves the finished repository
// into RustFS and removes the local one: the product restore then reads the
// point only through the private read channel of the appliance.
func TestNativeAgentPointProductRestoreAusRustFS(t *testing.T) {
	env := newS3AdapterlaufEnv(t)
	s3EnsureBucket(t, env)
	runAgentPointProductRestore(t, &env, false)
}

func runAgentPointProductRestore(t *testing.T, pool *s3AdapterlaufEnv, plans bool) {
	f := newSourceLauncher(t)
	metadata := newProductRestoreMetadata(t, f.plan.Profile.Root)
	targetKind := "local"
	if pool != nil {
		targetKind = "s3"
	}
	ctx := context.Background()
	markerControls(t, f.l.password)
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	controllerDir := filepath.Join(f.l.root, "agent-restore-controller")
	s, e := state.Initialize(ctx, controllerDir)
	must(e)
	defer func() { s.Close() }()
	for _, e := range []error{s.CreateSource(ctx, state.Source{ID: "source", Kind: "linux"}), s.CreateTarget(ctx, state.Target{ID: "repo", Kind: targetKind}), s.CreatePolicy(ctx, state.Policy{ID: "daily", SourceID: "source", TargetID: "repo"}), s.Enqueue(ctx, state.Job{ID: "job", PolicyID: "daily"})} {
		must(e)
	}
	serverKeys := filepath.Join(f.l.root, "agent-restore-keys")
	agentKeys := filepath.Join(f.l.root, "agent-restore-client-keys")
	must(secrets.InitializeIdentity(serverKeys))
	must(secrets.InitializeIdentity(agentKeys))
	must(s.InitializeVault(ctx, state.LocalVaultCaller(), filepath.Join(serverKeys, "recipient.txt")))
	must(s.PutVaultSecret(ctx, state.LocalVaultCaller(), state.VaultSecret{ID: "repository-password", SourceID: "source", RepositoryID: "repo", Purpose: "restic-password"}, 0, bytes.TrimSpace(f.l.password)))
	ca := issueNetworkCertificate(t, nil, 960, false)
	certificate := issueNetworkCertificate(t, &ca, 961, false)
	certificateRoots := x509.NewCertPool()
	certificateRoots.AddCert(ca.parsed)
	credential, e := access.VerifyClientCertificate(certificate.parsed, certificateRoots, nil, time.Now())
	must(e)
	token, e := s.InviteIdentity(ctx, access.Principal{ID: "agent", Role: access.Agent, SourceIDs: []string{"source"}, RepositoryIDs: []string{"repo"}}, credential, time.Now().UTC())
	must(e)
	_, e = s.EnrollIdentity(ctx, token, credential, time.Now().UTC())
	must(e)
	poolAt := time.Now().UTC()
	must(s.CreateJobPool(ctx, state.LocalVaultCaller(), state.JobPool{ID: "agent-restore-pool", Zone: "UTC", Hour: poolAt.Hour(), Minute: poolAt.Minute(), WindowMinutes: 5, MaxParallel: 1, CPU: 75, Memory: 85, IOPressure: 10, NetworkMbps: 800, StartGapSeconds: 5, PolicyIDs: []string{"daily"}}))
	admissionAt := time.Now().UTC()
	claim, e := s.ClaimNextObserved(ctx, admissionAt, 1, time.Minute, load.Sample{At: admissionAt, CPU: 20, Memory: 20, IOPressure: 1, NetworkBytesPerSecond: 1, Valid: true})
	must(e)
	must(s.BindAgentDispatch(ctx, claim, "agent", time.Now().UTC()))
	var nativeConfig struct {
		ID string `json:"id"`
	}
	must(json.Unmarshal(f.l.run(t, 0, "cat", "config"), &nativeConfig))
	rawConfig, e := os.ReadFile(filepath.Join(f.l.repo, "config"))
	must(e)
	configSum := sha256.Sum256(rawConfig)
	configDigest := hex.EncodeToString(configSum[:])
	bundle := filepath.Join(f.l.root, "agent-restore-binding")
	must(agentbinding.Initialize(bundle, []agentbinding.Registration{{AgentID: "agent", PolicyID: "daily", SourceID: "source", RepositoryID: "repo", SecretID: "repository-password", SecretVersion: 1, RecipientFile: filepath.Join(agentKeys, "recipient.txt"), NativeRepositoryID: nativeConfig.ID, NativeConfigSHA256: configDigest}}))
	registry, e := agentbinding.Open(bundle)
	must(e)
	binding, e := registry.Lookup("agent", "daily")
	must(e)
	offers, e := s.AgentOffers(ctx, credential.Fingerprint(), time.Now().UTC())
	must(e)
	if len(offers) != 1 {
		t.Fatalf("agent offers: %d", len(offers))
	}
	offer := offers[0]
	claim, e = s.InspectClaim(ctx, claim, time.Now().UTC())
	must(e)
	sealed, e := s.SealAgentJobSecret(ctx, claim, credential.Fingerprint(), binding, filepath.Join(serverKeys, "identity.txt"))
	must(e)
	agentIdentity, e := secrets.ReadIdentity(filepath.Join(agentKeys, "identity.txt"))
	must(e)
	client, _, _ := agentRunController(t, f.l, offer, s, credential.Fingerprint())
	// The fixture guard must release the runtime before the pinned start owns it.
	must(f.guard.Close())
	audit, e := s.AuditStatus(ctx)
	must(e)
	runner, e := agentrun.New(agentrun.Config{
		Poll: client.Poll,
		Watch: func(ctx context.Context, o agentwire.Offer, maximum time.Duration) (agentrun.Observation, error) {
			return client.Watch(ctx, o, maximum)
		},
		Report: client.Report,
		Grant:  func(o agentwire.Offer) ([]byte, error) { return append([]byte(nil), sealed...), nil },
		Launcher: agentrun.NativeLauncher{
			LauncherPath:   os.Getenv("URBACKUPOS_NATIVE_SOURCE_EXEC_BIN"),
			LauncherSHA256: os.Getenv("URBACKUPOS_NATIVE_SOURCE_EXEC_SHA256"),
			EnginePath:     f.l.bin,
			ProfileDir:     f.profileDir,
			Protected:      []string{f.l.repo, f.directory, os.Getenv("URBACKUPOS_NATIVE_SOURCE_EXEC_BIN"), f.l.bin},
			RepositoryPath: f.l.repo,
			RuntimeDir:     f.directory,
		},
		AgentID:            "agent",
		Identity:           agentIdentity,
		Instance:           audit.Instance,
		Binding:            agentwire.Binding{SourceID: "source", RepositoryID: "repo", PolicyIDs: []string{"daily"}},
		NativeRepositoryID: nativeConfig.ID,
		NativeConfigSHA256: configDigest,
		MaximumMillis:      60000,
		WatchMaximum:       30 * time.Second,
		Manifest:           true,
	})
	must(e)
	must(runner.Execute(ctx, offer))
	var points []snapshot
	if e := json.Unmarshal(f.l.run(t, 0, "snapshots"), &points); e != nil {
		t.Fatal("agent point inventory rejected", e)
	}
	points = dataPoints(points)
	if len(points) != 1 {
		t.Fatalf("agent point count: %d", len(points))
	}
	// The server-side completion owner verifies the snapshot independently and
	// is the only success owner of the agent job.
	verifierRuntime := filepath.Join(f.l.root, "agent-restore-completion-runtime")
	must(os.Mkdir(verifierRuntime, 0o700))
	must(os.Mkdir(filepath.Join(verifierRuntime, "tmp"), 0o700))
	verifier, e := native.OpenAgentCompletion(ctx, native.Config{Store: s, Binary: f.l.bin, RuntimeDirectory: verifierRuntime, VaultIdentity: filepath.Join(serverKeys, "identity.txt"), Bindings: []native.Binding{{PolicyID: "daily", SourceID: "source", RepositoryID: "repo", NativeRepositoryID: nativeConfig.ID, NativeConfigSHA256: configDigest, SourcePath: f.plan.Profile.Root, RepositoryPath: f.l.repo, Password: state.VaultReference{ID: "repository-password", Version: 1}}}})
	must(e)
	manifested, e := verifier.VerifyCompletion(ctx, claim, false)
	must(e)
	verified := manifested.Data
	if verified.SnapshotID != points[0].ID {
		t.Fatal("completion owner verified a different snapshot")
	}
	must(s.ResolveAgentCompletion(ctx, claim, time.Now().UTC(), state.Outcome{JobID: claim.ID, ExecutionID: claim.ExecutionID, Status: state.Committed, Reference: verified.SnapshotID, Quiescent: true}, manifested.Evidence()))
	must(verifier.Close())
	inventory, e := s.Inventory(ctx)
	must(e)
	var point state.Claim
	for _, job := range inventory {
		if job.ID == "job" {
			point = job
		}
	}
	if point.State != "succeeded" || point.Reference != verified.SnapshotID {
		t.Fatal("agent point not committed by the completion owner")
	}
	// A second queued backup job of the same agent policy must never be claimed
	// by the local restore owner.
	must(s.Enqueue(ctx, state.Job{ID: "agent-queued-backup", PolicyID: "daily"}))
	// Remove the original synthetic source only, via the held private root.
	sourceName := filepath.Base(f.plan.Profile.Root)
	if sourceName != "source[one]" || filepath.Join(f.l.root, sourceName) != f.plan.Profile.Root {
		t.Fatal("unexpected synthetic source location")
	}
	fixtureRoot, e := os.OpenRoot(f.l.root)
	must(e)
	must(fixtureRoot.RemoveAll(sourceName))
	must(fixtureRoot.Close())
	if _, err := os.Lstat(f.plan.Profile.Root); !os.IsNotExist(err) {
		t.Fatal("synthetic source must be absent", err)
	}
	restoreParent := filepath.Join(f.l.root, "agent-restore-parent")
	must(os.Mkdir(restoreParent, 0o700))
	restoreRegistry := filepath.Join(f.l.root, "agent-restore-bindings")
	runtimeDir := filepath.Join(f.l.root, "agent-restore-runtime")
	// The scratch directory is created by native.Initialize (create path);
	// pre-creating it would make the runtime initialization fail closed.
	scratchDir := filepath.Join(f.l.root, "agent-restore-scratch")
	launcherSHA := os.Getenv("URBACKUPOS_NATIVE_SOURCE_EXEC_SHA256")
	restoreBinding := native.Binding{PolicyID: "daily", SourceID: "source", RepositoryID: "repo", NativeRepositoryID: nativeConfig.ID, NativeConfigSHA256: configDigest, SourcePath: f.plan.Profile.Root, RepositoryPath: f.l.repo, Password: state.VaultReference{ID: "repository-password", Version: 1}, RestoreOnly: true}
	if pool != nil {
		prefix := objectRepoPrefix(t)
		uploadRepository(t, *pool, f.l.repo, prefix)
		for id, secret := range map[string][2]string{"pool-access": {"s3-access-key", pool.access}, "pool-secret": {"s3-secret-key", pool.secret}} {
			must(s.PutVaultSecret(ctx, state.LocalVaultCaller(), state.VaultSecret{ID: id, SourceID: "source", RepositoryID: "repo", Purpose: secret[0]}, 0, []byte(secret[1])))
		}
		restoreBinding.RepositoryPath, restoreBinding.RepositoryKind = "", "s3"
		restoreBinding.Endpoint, restoreBinding.CACertPath, restoreBinding.Bucket, restoreBinding.Prefix = pool.endpoint, pool.caPath, pool.bucket, prefix
		restoreBinding.S3AccessKey = &state.VaultReference{ID: "pool-access", Version: 1}
		restoreBinding.S3SecretKey = &state.VaultReference{ID: "pool-secret", Version: 1}
		must(os.RemoveAll(f.l.repo))
		must(os.Mkdir(f.l.repo, 0o700))
	}
	if plans {
		recipient, e := secrets.ReadRecipient(filepath.Join(agentKeys, "recipient.txt"))
		must(e)
		runAgentPlansRestore(t, f, s, metadata, server.AgentPlan{PolicyID: "daily", AgentID: "agent", AgentRecipient: recipient, SourcePath: restoreBinding.SourcePath, Endpoint: restoreBinding.Endpoint, CACertPath: restoreBinding.CACertPath, Bucket: restoreBinding.Bucket, Prefix: restoreBinding.Prefix, Password: restoreBinding.Password, AccessKey: *restoreBinding.S3AccessKey, SecretKey: *restoreBinding.S3SecretKey, NativeRepositoryID: nativeConfig.ID, NativeConfigSHA256: configDigest}, filepath.Join(serverKeys, "identity.txt"))
		return
	}
	must(restorebinding.Initialize(restoreRegistry, []restorebinding.Registration{{ID: "restore-volume", PolicyID: "daily", SourceID: "source", RepositoryID: "repo", Root: restoreParent}}, []string{controllerDir, filepath.Join(serverKeys, "identity.txt"), runtimeDir, f.l.repo, f.l.bin, os.Getenv("URBACKUPOS_NATIVE_SOURCE_EXEC_BIN"), scratchDir}))
	must(s.Close())
	controller, e := state.Open(ctx, controllerDir)
	must(e)
	localConfig := native.Config{Store: controller, Binary: f.l.bin, RuntimeDirectory: runtimeDir, VaultIdentity: filepath.Join(serverKeys, "identity.txt"), Bindings: []native.Binding{restoreBinding}, SourceProcess: &native.SourceProcessConfig{Binary: os.Getenv("URBACKUPOS_NATIVE_SOURCE_EXEC_BIN"), SHA256: launcherSHA, ScratchDirectory: scratchDir, MaximumMillis: 60000}, RestoreTargets: true, RestoreJobs: true}
	restoreProfile, e := restorebinding.Open(restoreRegistry, []string{controllerDir, filepath.Join(serverKeys, "identity.txt"), runtimeDir, f.l.repo, f.l.bin, os.Getenv("URBACKUPOS_NATIVE_SOURCE_EXEC_BIN"), scratchDir})
	must(e)
	destination, e := restoreProfile.Lookup("restore-volume", "daily")
	must(e)
	localConfig.RestoreDestinations = []restorebinding.Binding{destination}
	localAdapter, e := native.Initialize(ctx, localConfig)
	must(e)
	must(localAdapter.Close())
	must(controller.Close())

	// Product surface: the ordinary private server with a restore-only binding.
	serverCA := issueNetworkCertificate(t, nil, 970, false)
	serverCert := issueNetworkCertificate(t, &serverCA, 971, true)
	admin := issueNetworkCertificate(t, &serverCA, 972, false)
	roots := x509.NewCertPool()
	roots.AddCert(serverCA.parsed)
	adminCredential, e := access.VerifyClientCertificate(admin.parsed, roots, nil, time.Now())
	must(e)
	write := func(name string, data []byte) string {
		t.Helper()
		p := filepath.Join(f.l.root, name)
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	cfg := server.Config{
		Listen:            "127.0.0.1:0",
		CertificateFile:   write("agent-restore-server.crt", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: serverCert.parsed.Raw})),
		KeyFile:           write("agent-restore-server.key", serverCert.pem),
		ClientCAFile:      write("agent-restore-ca.crt", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: serverCA.parsed.Raw})),
		StateDir:          controllerDir,
		ManagedIdentities: true,
		Clients:           []server.Client{{ID: "admin", Role: "administrator", Fingerprint: adminCredential.Fingerprint()}},
		LocalJobs: &server.LocalJobs{
			Binary:           f.l.bin,
			RuntimeDirectory: runtimeDir,
			VaultIdentity:    filepath.Join(serverKeys, "identity.txt"),
			Bindings:         []native.Binding{restoreBinding},
			SourceProcess:    &native.SourceProcessConfig{Binary: os.Getenv("URBACKUPOS_NATIVE_SOURCE_EXEC_BIN"), SHA256: launcherSHA, ScratchDirectory: scratchDir, MaximumMillis: 60000},
			Workers:          1,
			OperationMillis:  60000,
			LeaseMillis:      2000,
			RecoveryMillis:   10000,
			Restores:         &server.LocalRestores{Automatic: true, Destinations: []server.LocalRestoreDestination{{Registry: restoreRegistry, DestinationID: "restore-volume", PolicyID: "daily"}}},
		},
	}
	listener, e := net.Listen("tcp", cfg.Listen)
	must(e)
	cfg.Listen = listener.Addr().String()
	cfg.BrowserOrigin = "https://" + cfg.Listen
	frontend, e := server.New(cfg)
	if e != nil {
		listener.Close()
		t.Fatal("agent point restore server open", e)
	}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- frontend.Serve(runCtx, listener) }()
	stopped := false
	stopServer := func() {
		if stopped {
			return
		}
		stopped = true
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error("agent point restore server stop", err)
			}
		case <-time.After(12 * time.Second):
			t.Error("agent point restore server did not join")
			frontend.Close()
		}
	}
	t.Cleanup(stopServer)
	transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, Certificates: []tls.Certificate{admin.certificate}, MinVersion: tls.VersionTLS13}}
	defer transport.CloseIdleConnections()
	clientHTTP := &http.Client{Transport: transport, Timeout: 10 * time.Second}
	origin := "https://" + listener.Addr().String()
	post := func(path, body string, want int) []byte {
		t.Helper()
		request, err := http.NewRequest("POST", origin+path, bytes.NewReader([]byte(body)))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Content-Type", "application/json")
		response, err := clientHTTP.Do(request)
		if err != nil {
			t.Fatal("restore command mTLS", err)
		}
		raw, readErr := io.ReadAll(io.LimitReader(response.Body, 8192))
		response.Body.Close()
		if readErr != nil || response.StatusCode != want {
			t.Fatalf("restore command %s status %d want %d: %s", path, response.StatusCode, want, raw)
		}
		return raw
	}
	previewRaw := post("/api/v1/restores/preview", `{"point_job_id":"job","destination_id":"restore-volume","paths":["."]}`, 200)
	var preview state.RestorePreview
	if json.Unmarshal(previewRaw, &preview) != nil || preview.PointJobID != "job" || preview.DestinationID != "restore-volume" || !reflect.DeepEqual(preview.Paths, []string{"."}) {
		t.Fatal("restore preview changed the selection")
	}
	if entries, err := os.ReadDir(restoreParent); err != nil || len(entries) != 0 {
		t.Fatal("preview created a target", err)
	}
	for range 2 {
		post("/api/v1/restores", `{"id":"agent-point-restore","point_job_id":"job","destination_id":"restore-volume","paths":["."]}`, 202)
	}
	completed := false
	until := time.Now().Add(120 * time.Second)
	for time.Now().Before(until) {
		response, err := clientHTTP.Get(origin + "/api/v1/jobs/agent-point-restore")
		if err != nil {
			t.Fatal("restore status TLS", err)
		}
		raw, readErr := io.ReadAll(io.LimitReader(response.Body, 8192))
		response.Body.Close()
		var job state.Job
		if readErr != nil || response.StatusCode != 200 || json.Unmarshal(raw, &job) != nil {
			t.Fatal("restore status unavailable")
		}
		if job.State == "succeeded" {
			completed = true
			break
		}
		if job.State == "failed" {
			t.Fatal("agent point product restore failed")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !completed {
		t.Fatal("agent point product restore did not commit")
	}
	stopServer()
	finalStore, e := state.Open(ctx, controllerDir)
	must(e)
	inventory, e = finalStore.Inventory(ctx)
	must(e)
	var restored, queued state.Claim
	for _, job := range inventory {
		switch job.ID {
		case "agent-point-restore":
			restored = job
		case "agent-queued-backup":
			queued = job
		}
	}
	if restored.State != "succeeded" || restored.Attempt != 1 || restored.ExecutionID == "" || restored.Reference == "" {
		finalStore.Close()
		t.Fatalf("restore commit missing: %s attempt %d", restored.State, restored.Attempt)
	}
	if queued.State != "queued" || queued.Attempt != 0 || queued.ExecutionID != "" {
		finalStore.Close()
		t.Fatalf("local runner claimed the agent policy backup job: %s attempt %d", queued.State, queued.Attempt)
	}
	must(finalStore.Close())
	// A finished restore must not block the next start: the recovery inventory
	// verifies the historical execution without a live claim.
	restarted, e := server.New(cfg)
	must(e)
	restartListener, e := net.Listen("tcp", cfg.Listen)
	must(e)
	restartCtx, stopRestarted := context.WithCancel(ctx)
	restartDone := make(chan error, 1)
	go func() { restartDone <- restarted.Serve(restartCtx, restartListener) }()
	reachable := false
	for until := time.Now().Add(20 * time.Second); time.Now().Before(until) && !reachable; {
		select {
		case err := <-restartDone:
			stopRestarted()
			t.Fatal("server did not restart after a finished restore: ", err)
		default:
		}
		if response, err := clientHTTP.Get(origin + "/api/v1/jobs/agent-point-restore"); err == nil {
			response.Body.Close()
			reachable = response.StatusCode == http.StatusOK
		}
		time.Sleep(50 * time.Millisecond)
	}
	stopRestarted()
	if err := <-restartDone; err != nil || !reachable {
		t.Fatal("restarted server", reachable, err)
	}
	restoredRoot := filepath.Join(restoreParent, "restore-"+restored.ExecutionID)
	metadata.check(t, restoredRoot)
	if _, err := os.Lstat(f.plan.Profile.Root); !os.IsNotExist(err) {
		t.Fatal("original source reappeared")
	}
	files, bytesScanned := scanTreeForMarker(t, f.l.root, f.l.password, 24)
	t.Logf("actual agent point product restore: mTLS preview/create, restore-only local binding, %d-entry content/metadata comparison, one attempt, queued agent backup job untouched", len(metadata.files))
	t.Logf("marker-free private fixture: %d state files, %d bytes scanned", files, bytesScanned)
}

// productRestoreMetadata is the synthetic source inventory of the product
// restore probe. It carries content, modes, mtime, a user xattr, a hardlink,
// an in-tree symlink and an external symlink target — but deliberately no
// named-user POSIX ACL: the restore process boundary maps exactly one uid/gid
// into its private user namespace, so an ACL entry naming another uid cannot be
// set there (kernel EINVAL). That boundary is an open product finding, and the
// local restore owner fences instead of reporting a partial restore as success.
type productRestoreMetadata struct {
	files   map[string]fileProof
	uid     uint32
	gid     uint32
	outside string
}

func newProductRestoreMetadata(t *testing.T, source string) productRestoreMetadata {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	outside := filepath.Join(filepath.Dir(source), "outside-agent-source")
	must(os.WriteFile(outside, []byte(agentOutsideContent), 0o600))
	must(os.Symlink("../"+filepath.Base(outside), filepath.Join(source, "outside-link")))
	kept := filepath.Join(source, "kept.txt")
	must(os.Link(kept, filepath.Join(source, "hard-link")))
	must(os.Symlink("kept.txt", filepath.Join(source, "in-tree-link")))
	must(unix.Setxattr(kept, "user.urbackupos-lab", []byte("synthetic-agent-xattr"), 0))
	modified := time.Unix(1_700_000_000, 123_456_789)
	must(os.Chtimes(kept, modified, modified))
	var st unix.Stat_t
	must(unix.Lstat(kept, &st))
	files, err := manifest(source)
	must(err)
	if _, ok := files["cache/private.txt"]; !ok || files["kept.txt"].Xattr != "synthetic-agent-xattr" {
		t.Fatal("metadata or exclusion control is missing from source fixture")
	}
	for path := range files {
		if path == "cache" || strings.HasPrefix(path, "cache/") {
			delete(files, path)
		}
	}
	return productRestoreMetadata{files: files, uid: st.Uid, gid: st.Gid, outside: outside}
}

func (m productRestoreMetadata) check(t *testing.T, root string) {
	t.Helper()
	got, err := manifest(root) // WalkDir and Lstat do not follow the link targets.
	if err != nil || !reflect.DeepEqual(got, m.files) {
		t.Fatalf("restored inventory/content/mode/mtime/xattr/link text differs: %v", err)
	}
	kept := filepath.Join(root, "kept.txt")
	var original, alias unix.Stat_t
	if err := unix.Lstat(kept, &original); err != nil {
		t.Fatal(err)
	}
	if err := unix.Lstat(filepath.Join(root, "hard-link"), &alias); err != nil {
		t.Fatal(err)
	}
	if original.Uid != m.uid || original.Gid != m.gid || original.Dev != alias.Dev || original.Ino != alias.Ino || original.Nlink != 2 {
		t.Fatal("restored ownership or hardlink identity differs")
	}
	if _, err := os.Lstat(filepath.Join(filepath.Dir(root), filepath.Base(m.outside))); !os.IsNotExist(err) {
		t.Fatal("external symlink target was materialized beside the restore root", err)
	}
	if data, err := os.ReadFile(m.outside); err != nil || string(data) != agentOutsideContent {
		t.Fatal("restore modified the file outside the isolated target", err)
	}
	if _, err := unix.Getxattr(kept, agentRestoreACL, nil); !errors.Is(err, unix.ENODATA) {
		t.Fatal("restored file unexpectedly carries a named-user ACL", err)
	}
}
