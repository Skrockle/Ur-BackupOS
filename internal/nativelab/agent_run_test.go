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
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/agentbinding"
	"ur-backupos/internal/agentclient"
	"ur-backupos/internal/agentrun"
	"ur-backupos/internal/agentwire"
	"ur-backupos/internal/backuptags"
	"ur-backupos/internal/load"
	"ur-backupos/internal/pki"
	native "ur-backupos/internal/restic"
	"ur-backupos/internal/secrets"
	"ur-backupos/internal/state"
)

// agentRunController serves the live dispatch offers and records every
// status report into the durable dispatch observation through the store
// admission, like the productive controller does. The offer parameter
// documents the dispatch the caller set up; the handler itself always
// serves the current controller state.
func agentRunController(t *testing.T, l nativeLab, offer agentwire.Offer, store *state.Store, fingerprint string, onStatus ...func()) (*agentclient.Client, string, *int) {
	t.Helper()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	keys, ca, request, issued := filepath.Join(l.root, "run-transport-keys"), filepath.Join(l.root, "run-ca"), filepath.Join(l.root, "run-request"), filepath.Join(l.root, "run-issued")
	must(secrets.InitializeIdentity(keys))
	identity, recipient := filepath.Join(keys, "identity.txt"), filepath.Join(keys, "recipient.txt")
	must(pki.InitializeAuthority(ca, recipient))
	must(pki.CreateRequest(request, recipient))
	must(pki.Issue(ca, identity, filepath.Join(request, "request.pem"), issued))
	caFile := filepath.Join(ca, "ca.pem")
	public, e := os.ReadFile(caFile)
	must(e)
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(public) {
		t.Fatal("invalid synthetic run CA")
	}
	reports := 0
	front := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 {
			t.Error("missing verified run mTLS")
			w.WriteHeader(403)
			return
		}
		if r.URL.Path == "/api/v1/agent/status" {
			data, e := io.ReadAll(io.LimitReader(r.Body, agentwire.MaxStatusBytes+1))
			if e != nil {
				t.Error(e)
				w.WriteHeader(400)
				return
			}
			if _, e := agentwire.DecodeStatus(data); e != nil {
				t.Error("agent run status did not decode")
				w.WriteHeader(400)
				return
			}
			if e := store.RecordAgentStatus(r.Context(), fingerprint, data, time.Now().UTC()); e != nil {
				t.Error("agent run status report not durably recorded", e)
				w.WriteHeader(400)
				return
			}
			reports++
			for _, notify := range onStatus {
				notify()
			}
			w.WriteHeader(204)
			return
		}
		if r.Method != "GET" || r.URL.Path != "/api/v1/agent/offers" {
			t.Error("unexpected agent run controller path")
			w.WriteHeader(403)
			return
		}
		live, e := store.AgentOffers(r.Context(), fingerprint, time.Now().UTC())
		if e != nil {
			t.Error("agent run offers unavailable", e)
			w.WriteHeader(503)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(live)
	}))
	front.TLS = &tls.Config{MinVersion: tls.VersionTLS13, ClientCAs: roots, ClientAuth: tls.RequireAndVerifyClientCert}
	front.StartTLS()
	t.Cleanup(front.Close)
	serverCA := filepath.Join(l.root, "run-server-ca.pem")
	must(os.WriteFile(serverCA, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: front.Certificate().Raw}), 0o600))
	client, e := agentclient.New(agentclient.Config{ControllerURL: front.URL, ServerCAFile: serverCA, ClientCAFile: caFile, RequestDirectory: request, IdentityFile: identity, CertificateFile: filepath.Join(issued, "certificate.pem"), Binding: agentwire.Binding{SourceID: "source", RepositoryID: "repo", PolicyIDs: []string{"daily"}}})
	must(e)
	t.Cleanup(client.Close)
	return client, front.URL, &reports
}

func TestNativeAgentRunDoesNotInheritServiceLog(t *testing.T) {
	lab := newLab(t)
	log, err := os.OpenFile(filepath.Join(lab.root, "service.log"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 55*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "-test.run=^TestNativeAgentRunTiesWatchGrantLauncherAndServerCompletion$", "-test.v", "-test.count=1")
	cmd.Stdout, cmd.Stderr = log, log
	runErr := cmd.Run()
	if _, err := log.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	const logLimit = 64 << 10
	output, err := io.ReadAll(io.LimitReader(log, logLimit+1))
	if err != nil || len(output) > logLimit {
		t.Fatal("agent service log unavailable or too large", err)
	}
	if bytes.Contains(output, []byte("source-launcher: supervisor-roles-fd-1")) {
		t.Fatal("native launcher inherited the agent service file instead of a private pipe")
	}
	if runErr != nil || !bytes.Contains(output, []byte("--- PASS: TestNativeAgentRunTiesWatchGrantLauncherAndServerCompletion ")) {
		t.Fatal("exact native agent backup/restore control did not pass; output withheld", runErr)
	}
	if bytes.Contains(output, []byte("\"message_type\"")) || bytes.Contains(output, []byte("source-launcher:")) {
		t.Fatal("raw native output appeared in the agent service log")
	}
	t.Log("actual native agent launch and verified backup/restore succeeded with a regular private service log; raw engine output stayed out")
}

func TestNativeAgentRunTiesWatchGrantLauncherAndServerCompletion(t *testing.T) {
	f := newSourceLauncher(t)
	metadata := newAgentRestoreMetadata(t, f.plan.Profile.Root)
	ctx := context.Background()
	// Marker evidence for the agent completion chain: the detector must
	// recognize this run's synthetic password first, then the whole flow
	// (watch, grant, launcher backup, server completion, resolve) stays inside
	// the journal capture window.
	markerControls(t, f.l.password)
	stopJournal := startJournalMarkerCheck(t, f.l.password)
	hostStart := time.Now()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	s, e := state.Initialize(ctx, filepath.Join(f.l.root, "run-controller"))
	must(e)
	defer s.Close()
	for _, e := range []error{s.CreateSource(ctx, state.Source{ID: "source", Kind: "linux"}), s.CreateTarget(ctx, state.Target{ID: "repo", Kind: "local"}), s.CreatePolicy(ctx, state.Policy{ID: "daily", SourceID: "source", TargetID: "repo"}), s.Enqueue(ctx, state.Job{ID: "job", PolicyID: "daily"})} {
		must(e)
	}
	serverKeys := filepath.Join(f.l.root, "run-vault-keys")
	agentKeys := filepath.Join(f.l.root, "run-agent-keys")
	must(secrets.InitializeIdentity(serverKeys))
	must(secrets.InitializeIdentity(agentKeys))
	must(s.InitializeVault(ctx, state.LocalVaultCaller(), filepath.Join(serverKeys, "recipient.txt")))
	must(s.PutVaultSecret(ctx, state.LocalVaultCaller(), state.VaultSecret{ID: "repository-password", SourceID: "source", RepositoryID: "repo", Purpose: "restic-password"}, 0, bytes.TrimSpace(f.l.password)))
	ca := issueNetworkCertificate(t, nil, 900, false)
	certificate := issueNetworkCertificate(t, &ca, 901, false)
	certificateRoots := x509.NewCertPool()
	certificateRoots.AddCert(ca.parsed)
	credential, e := access.VerifyClientCertificate(certificate.parsed, certificateRoots, nil, time.Now())
	must(e)
	token, e := s.InviteIdentity(ctx, access.Principal{ID: "agent", Role: access.Agent, SourceIDs: []string{"source"}, RepositoryIDs: []string{"repo"}}, credential, time.Now().UTC())
	must(e)
	_, e = s.EnrollIdentity(ctx, token, credential, time.Now().UTC())
	must(e)
	poolAt := time.Now().UTC()
	must(s.CreateJobPool(ctx, state.LocalVaultCaller(), state.JobPool{ID: "run-pool", Zone: "UTC", Hour: poolAt.Hour(), Minute: poolAt.Minute(), WindowMinutes: 5, MaxParallel: 1, CPU: 75, Memory: 85, IOPressure: 10, NetworkMbps: 800, StartGapSeconds: 5, PolicyIDs: []string{"daily"}}))
	admissionAt := time.Now().UTC()
	claim, e := s.ClaimNextObserved(ctx, admissionAt, 1, time.Minute, load.Sample{At: admissionAt, CPU: 20, Memory: 20, IOPressure: 1, NetworkBytesPerSecond: 1, Valid: true})
	must(e)
	must(s.BindAgentDispatch(ctx, claim, "agent", time.Now().UTC()))
	var nativeConfig struct {
		ID string `json:"id"`
	}
	must(json.Unmarshal(f.l.run(t, 0, "cat", "config"), &nativeConfig))
	raw, e := os.ReadFile(filepath.Join(f.l.repo, "config"))
	must(e)
	digest := sha256.Sum256(raw)
	bundle := filepath.Join(f.l.root, "run-binding")
	must(agentbinding.Initialize(bundle, []agentbinding.Registration{{AgentID: "agent", PolicyID: "daily", SourceID: "source", RepositoryID: "repo", SecretID: "repository-password", SecretVersion: 1, RecipientFile: filepath.Join(agentKeys, "recipient.txt"), NativeRepositoryID: nativeConfig.ID, NativeConfigSHA256: hex.EncodeToString(digest[:])}}))
	registry, e := agentbinding.Open(bundle)
	must(e)
	binding, e := registry.Lookup("agent", "daily")
	must(e)
	offers, e := s.AgentOffers(ctx, credential.Fingerprint(), time.Now().UTC())
	must(e)
	if len(offers) != 1 || claim.StartBefore.IsZero() || !claim.StartBeforeKnown || !offers[0].StartBefore.Equal(claim.StartBefore) {
		t.Fatal("agent run lost durable admission")
	}
	offer := offers[0]
	claim, e = s.InspectClaim(ctx, claim, time.Now().UTC())
	must(e)
	sealed, e := s.SealAgentJobSecret(ctx, claim, credential.Fingerprint(), binding, filepath.Join(serverKeys, "identity.txt"))
	must(e)
	agentIdentity, e := secrets.ReadIdentity(filepath.Join(agentKeys, "identity.txt"))
	must(e)
	client, _, reports := agentRunController(t, f.l, offer, s, credential.Fingerprint())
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
		NativeConfigSHA256: hex.EncodeToString(digest[:]),
		MaximumMillis:      60000,
		WatchMaximum:       30 * time.Second,
		Manifest:           true,
	})
	must(e)
	must(runner.Execute(ctx, offer))
	current, e := s.InspectClaim(ctx, claim, time.Now().UTC())
	must(e)
	if current.State != "running" || current.ExecutionID != claim.ExecutionID || !current.StartBeforeKnown || !current.StartBefore.Equal(offer.StartBefore) {
		t.Fatal("agent run fabricated job completion")
	}
	var points []snapshot
	if e := json.Unmarshal(f.l.run(t, 0, "snapshots"), &points); e != nil {
		t.Fatal("agent run inventory rejected")
	}
	points = dataPoints(points)
	if len(points) != 1 || !nativeID(points[0].ID) || !nativeID(points[0].Tree) || points[0].Hostname != f.plan.Profile.SourceID || !reflect.DeepEqual(points[0].Paths, []string{f.plan.Profile.Root}) {
		t.Fatal("agent run independent snapshot binding missing")
	}
	if len(points[0].Tags) != 4 {
		t.Fatal("agent run snapshot attribution differs")
	}
	parsedInstance, parsedPolicy, parsedJob, parsedExecution, e := backuptags.Parse(points[0].Tags)
	must(e)
	if parsedInstance != audit.Instance || parsedPolicy != "daily" || parsedJob != "job" || parsedExecution != claim.ExecutionID {
		t.Fatal("agent run snapshot identity differs")
	}
	// The evidence contract gates the resolve on the terminal process-end
	// observation the real runner reported over the recording transport.
	candidates, e := s.AgentCompletionCandidates(ctx, time.Now().UTC())
	must(e)
	if len(candidates) != 1 || candidates[0].Claim.ExecutionID != claim.ExecutionID || candidates[0].Identity != "agent" {
		t.Fatal("terminal ended observation not enumerated for completion", candidates)
	}
	// The server-side completion owner verifies independently and is the sole
	// success owner; the agent run never committed.
	var repoConfig struct {
		ID      string `json:"id"`
		Version int    `json:"version"`
	}
	must(json.Unmarshal(f.l.run(t, 0, "cat", "config"), &repoConfig))
	rawConfig, e := os.ReadFile(filepath.Join(f.l.repo, "config"))
	must(e)
	configSum := sha256.Sum256(rawConfig)
	runtimeDir := filepath.Join(f.l.root, "run-completion-runtime")
	must(os.Mkdir(runtimeDir, 0o700))
	must(os.Mkdir(filepath.Join(runtimeDir, "tmp"), 0o700))
	verifier, e := native.OpenAgentCompletion(ctx, native.Config{Store: s, Binary: f.l.bin, RuntimeDirectory: runtimeDir, VaultIdentity: filepath.Join(serverKeys, "identity.txt"), Bindings: []native.Binding{{PolicyID: "daily", SourceID: "source", RepositoryID: "repo", NativeRepositoryID: repoConfig.ID, NativeConfigSHA256: hex.EncodeToString(configSum[:]), SourcePath: f.plan.Profile.Root, RepositoryPath: f.l.repo, Password: state.VaultReference{ID: "repository-password", Version: 1}}}})
	must(e)
	completed, e := verifier.VerifyCompletion(ctx, claim, false)
	must(e)
	verified := completed.Data
	if len(verified.SnapshotID) != 64 || verified.SnapshotID != points[0].ID {
		t.Fatal("completion owner verified a different snapshot")
	}
	must(s.ResolveAgentCompletion(ctx, claim, time.Now().UTC(), state.Outcome{JobID: claim.ID, ExecutionID: claim.ExecutionID, Status: state.Committed, Reference: verified.SnapshotID, Quiescent: true}, completed.Evidence()))
	inventory, e := s.Inventory(ctx)
	if e != nil || len(inventory) != 1 || inventory[0].State != "succeeded" || inventory[0].Reference != verified.SnapshotID {
		t.Fatal("server-side completion owner did not resolve the agent job", e, inventory)
	}
	if entries, e := os.ReadDir(filepath.Join(f.l.repo, "locks")); e != nil || len(entries) != 0 {
		t.Fatal("unexpected native locks after resolve", e, entries)
	}
	must(verifier.Close())
	if *reports < 2 {
		t.Fatal("agent run status reports missing")
	}
	f.l.run(t, 0, "check", "--read-data")
	restoreParent := filepath.Join(f.l.root, "agent-probe-restore")
	must(os.Mkdir(restoreParent, 0o700))
	restoreDir := filepath.Join(restoreParent, "data")
	must(os.Mkdir(restoreDir, 0o700))
	// Remove only the synthetic source of this invocation, via the held
	// private fixture root. A renamed source would still be readable here.
	sourceName := filepath.Base(f.plan.Profile.Root)
	if sourceName != "source[one]" || filepath.Join(f.l.root, sourceName) != f.plan.Profile.Root {
		t.Fatal("unexpected synthetic source location")
	}
	fixtureRoot, e := os.OpenRoot(f.l.root)
	must(e)
	defer fixtureRoot.Close()
	must(fixtureRoot.RemoveAll(sourceName))
	assertSourceAbsent := func() {
		t.Helper()
		if _, err := fixtureRoot.Lstat(sourceName); !os.IsNotExist(err) {
			t.Fatal("synthetic source must be absent", err)
		}
	}
	assertSourceAbsent()
	f.l.run(t, 0, "restore", points[0].ID+":"+f.plan.Profile.Root, "--target", restoreDir, "--verify", "--overwrite", "never")
	metadata.check(t, restoreDir)
	assertSourceAbsent()
	// The private fixture tree (server state, sealed grant, agent bundle,
	// launcher profile, runtime journals and the native repository) and the
	// whole host journal window of the run stay free of the plaintext marker.
	stateFiles, stateBytes := scanTreeForMarker(t, f.l.root, f.l.password, 24)
	stopJournal()
	scanHostJournalWindow(t, hostStart, time.Now(), f.l.password, os.Getenv("URBACKUPOS_NATIVE_JOURNAL_UNIT"))
	t.Logf("marker-free agent completion chain: %d state files (%d bytes)", stateFiles, stateBytes)
	t.Log("synthetic CLI restore verified agent-produced contents, Linux metadata, links and path boundaries without the original source; not the product restore path")
	t.Log("actual agent run: encrypted-PKI mTLS watch, bound age grant, pinned launcher backup, fixed status binding and independent server-side completion resolve; the claim stayed protected and no fabricated commit occurred")
}

// TestNativeAgentRunMissingSourceRightsFencesCompletion proves the missing-
// rights acceptance case with the real chain: one unreadable regular file in
// the synthetic source root makes the pinned launcher run fail; the runner
// records the durable terminal failed observation on the recording
// transport, the completion enumeration and a manual resolve stay fenced,
// the claim keeps running and no stale native lock survives the failed run.
func TestNativeAgentRunMissingSourceRightsFencesCompletion(t *testing.T) {
	f := newSourceLauncher(t)
	ctx := context.Background()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	// Missing-rights fixture: one unreadable regular file inside the
	// synthetic source root. The pinned launcher runs under the same
	// unprivileged profile, so the engine cannot read this file, while the
	// readable fixture files stay valid and attribute the failure to the
	// missing rights alone.
	denied := filepath.Join(f.plan.Profile.Root, "denied.txt")
	must(os.WriteFile(denied, []byte("synthetic denied payload"), 0o600))
	must(os.Chmod(denied, 0o000))
	if _, e := os.ReadFile(denied); !os.IsPermission(e) {
		t.Fatal("synthetic denied source file stayed readable", e)
	}
	s, e := state.Initialize(ctx, filepath.Join(f.l.root, "run-controller"))
	must(e)
	defer s.Close()
	for _, e := range []error{s.CreateSource(ctx, state.Source{ID: "source", Kind: "linux"}), s.CreateTarget(ctx, state.Target{ID: "repo", Kind: "local"}), s.CreatePolicy(ctx, state.Policy{ID: "daily", SourceID: "source", TargetID: "repo"}), s.Enqueue(ctx, state.Job{ID: "job", PolicyID: "daily"})} {
		must(e)
	}
	serverKeys := filepath.Join(f.l.root, "run-vault-keys")
	agentKeys := filepath.Join(f.l.root, "run-agent-keys")
	must(secrets.InitializeIdentity(serverKeys))
	must(secrets.InitializeIdentity(agentKeys))
	must(s.InitializeVault(ctx, state.LocalVaultCaller(), filepath.Join(serverKeys, "recipient.txt")))
	must(s.PutVaultSecret(ctx, state.LocalVaultCaller(), state.VaultSecret{ID: "repository-password", SourceID: "source", RepositoryID: "repo", Purpose: "restic-password"}, 0, bytes.TrimSpace(f.l.password)))
	ca := issueNetworkCertificate(t, nil, 900, false)
	certificate := issueNetworkCertificate(t, &ca, 901, false)
	certificateRoots := x509.NewCertPool()
	certificateRoots.AddCert(ca.parsed)
	credential, e := access.VerifyClientCertificate(certificate.parsed, certificateRoots, nil, time.Now())
	must(e)
	token, e := s.InviteIdentity(ctx, access.Principal{ID: "agent", Role: access.Agent, SourceIDs: []string{"source"}, RepositoryIDs: []string{"repo"}}, credential, time.Now().UTC())
	must(e)
	_, e = s.EnrollIdentity(ctx, token, credential, time.Now().UTC())
	must(e)
	poolAt := time.Now().UTC()
	must(s.CreateJobPool(ctx, state.LocalVaultCaller(), state.JobPool{ID: "run-pool", Zone: "UTC", Hour: poolAt.Hour(), Minute: poolAt.Minute(), WindowMinutes: 5, MaxParallel: 1, CPU: 75, Memory: 85, IOPressure: 10, NetworkMbps: 800, StartGapSeconds: 5, PolicyIDs: []string{"daily"}}))
	admissionAt := time.Now().UTC()
	claim, e := s.ClaimNextObserved(ctx, admissionAt, 1, time.Minute, load.Sample{At: admissionAt, CPU: 20, Memory: 20, IOPressure: 1, NetworkBytesPerSecond: 1, Valid: true})
	must(e)
	must(s.BindAgentDispatch(ctx, claim, "agent", time.Now().UTC()))
	var nativeConfig struct {
		ID string `json:"id"`
	}
	must(json.Unmarshal(f.l.run(t, 0, "cat", "config"), &nativeConfig))
	raw, e := os.ReadFile(filepath.Join(f.l.repo, "config"))
	must(e)
	digest := sha256.Sum256(raw)
	bundle := filepath.Join(f.l.root, "run-binding")
	must(agentbinding.Initialize(bundle, []agentbinding.Registration{{AgentID: "agent", PolicyID: "daily", SourceID: "source", RepositoryID: "repo", SecretID: "repository-password", SecretVersion: 1, RecipientFile: filepath.Join(agentKeys, "recipient.txt"), NativeRepositoryID: nativeConfig.ID, NativeConfigSHA256: hex.EncodeToString(digest[:])}}))
	registry, e := agentbinding.Open(bundle)
	must(e)
	binding, e := registry.Lookup("agent", "daily")
	must(e)
	offers, e := s.AgentOffers(ctx, credential.Fingerprint(), time.Now().UTC())
	must(e)
	if len(offers) != 1 || claim.StartBefore.IsZero() || !claim.StartBeforeKnown || !offers[0].StartBefore.Equal(claim.StartBefore) {
		t.Fatal("missing-rights agent run lost durable admission")
	}
	offer := offers[0]
	claim, e = s.InspectClaim(ctx, claim, time.Now().UTC())
	must(e)
	sealed, e := s.SealAgentJobSecret(ctx, claim, credential.Fingerprint(), binding, filepath.Join(serverKeys, "identity.txt"))
	must(e)
	agentIdentity, e := secrets.ReadIdentity(filepath.Join(agentKeys, "identity.txt"))
	must(e)
	client, _, reports := agentRunController(t, f.l, offer, s, credential.Fingerprint())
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
		NativeConfigSHA256: hex.EncodeToString(digest[:]),
		MaximumMillis:      60000,
		WatchMaximum:       30 * time.Second,
	})
	must(e)
	must(runner.Execute(ctx, offer))
	// The missing-rights failure is the durable terminal failed observation
	// for this execution on the recording transport.
	if *reports < 2 {
		t.Fatal("missing-rights agent run status reports missing")
	}
	// The failed observation fences the completion enumeration and a manual
	// resolve; the failed run never becomes a success.
	candidates, e := s.AgentCompletionCandidates(ctx, time.Now().UTC())
	must(e)
	if len(candidates) != 0 {
		t.Fatal("missing source rights admitted agent completion", candidates)
	}
	fabricated := hex.EncodeToString(make([]byte, 32))
	if e := s.ResolveAgentCompletion(ctx, claim, time.Now().UTC(), state.Outcome{JobID: claim.ID, ExecutionID: claim.ExecutionID, Status: state.Committed, Reference: fabricated, Quiescent: true}, state.AgentManifestEvidence{}); e == nil {
		t.Fatal("manual resolve accepted an agent run without terminal ended observation")
	}
	current, e := s.InspectClaim(ctx, claim, time.Now().UTC())
	must(e)
	if current.State != "running" || current.ExecutionID != claim.ExecutionID || !current.StartBeforeKnown || !current.StartBefore.Equal(offer.StartBefore) {
		t.Fatal("missing-rights agent run changed the protected claim", current.State)
	}
	// The denied file stays unreadable and the repository carries no stale
	// native lock from the failed run.
	if _, e := os.ReadFile(denied); !os.IsPermission(e) {
		t.Fatal("denied source file permissions changed during the run", e)
	}
	if entries, e := os.ReadDir(filepath.Join(f.l.repo, "locks")); e != nil || len(entries) != 0 {
		t.Fatal("unexpected native locks after the failed agent run", e, entries)
	}
	var points []snapshot
	if e := json.Unmarshal(f.l.run(t, 0, "snapshots"), &points); e != nil {
		t.Fatal("missing-rights snapshot inventory rejected", e)
	}
	if len(points) > 1 {
		t.Fatal("missing-rights agent run produced unexpected snapshots", len(points))
	}
	t.Logf("missing source rights: pinned launcher failed, %d native snapshot(s) present, none admitted", len(points))
	t.Log("actual agent run: unreadable synthetic source file, durable terminal failed observation, fenced completion; the claim stayed protected without a stale native lock")
}
