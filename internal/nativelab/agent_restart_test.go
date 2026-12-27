//go:build linux && amd64

package nativelab

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/agentbinding"
	"ur-backupos/internal/agentclient"
	"ur-backupos/internal/agentrun"
	"ur-backupos/internal/agentwire"
	"ur-backupos/internal/backuptags"
	"ur-backupos/internal/load"
	native "ur-backupos/internal/restic"
	"ur-backupos/internal/secrets"
	"ur-backupos/internal/state"
)

// agentVictimConfig carries the parent-provided plumbing for the mid-run
// agent process. It contains only paths, URLs and digests; secret values stay
// in their owner-only files.
type agentVictimConfig struct {
	ControllerURL     string          `json:"controller_url"`
	ServerCAFile      string          `json:"server_ca_file"`
	ClientCAFile      string          `json:"client_ca_file"`
	RequestDirectory  string          `json:"request_directory"`
	IdentityFile      string          `json:"identity_file"`
	CertificateFile   string          `json:"certificate_file"`
	GrantFile         string          `json:"grant_file"`
	AgentIdentityFile string          `json:"agent_identity_file"`
	Offer             agentwire.Offer `json:"offer"`
	LauncherPath      string          `json:"launcher_path"`
	LauncherSHA256    string          `json:"launcher_sha256"`
	EnginePath        string          `json:"engine_path"`
	ProfileDir        string          `json:"profile_dir"`
	RepositoryPath    string          `json:"repository_path"`
	RuntimeDir        string          `json:"runtime_dir"`
	Protected         []string        `json:"protected"`
	NativeRepository  string          `json:"native_repository_id"`
	NativeConfigSHA   string          `json:"native_config_sha256"`
	Instance          string          `json:"instance"`
	MaximumMillis     int64           `json:"maximum_millis"`
	WatchMaximumMS    int64           `json:"watch_maximum_ms"`
}

// TestNativeAgentRunMidRunVictim runs one full agent execution against the
// parent-provided dispatch. The restart test kills this process mid-backup;
// a normal return means the kill window was missed and fails the parent.
func TestNativeAgentRunMidRunVictim(t *testing.T) {
	configPath := os.Getenv("URBACKUPOS_TEST_VICTIM_CONFIG")
	if configPath == "" {
		t.Skip("agent restart victim requires the parent-provided configuration")
	}
	raw, e := os.ReadFile(configPath)
	if e != nil {
		t.Fatal(e)
	}
	var cfg agentVictimConfig
	if e := json.Unmarshal(raw, &cfg); e != nil {
		t.Fatal(e)
	}
	client, e := agentclient.New(agentclient.Config{ControllerURL: cfg.ControllerURL, ServerCAFile: cfg.ServerCAFile, ClientCAFile: cfg.ClientCAFile, RequestDirectory: cfg.RequestDirectory, IdentityFile: cfg.IdentityFile, CertificateFile: cfg.CertificateFile, Binding: agentwire.Binding{SourceID: "source", RepositoryID: "repo", PolicyIDs: []string{"daily"}}})
	if e != nil {
		t.Fatal(e)
	}
	defer client.Close()
	sealed, e := os.ReadFile(cfg.GrantFile)
	if e != nil {
		t.Fatal(e)
	}
	agentIdentity, e := secrets.ReadIdentity(cfg.AgentIdentityFile)
	if e != nil {
		t.Fatal(e)
	}
	runner, e := agentrun.New(agentrun.Config{
		Poll: client.Poll,
		Watch: func(ctx context.Context, o agentwire.Offer, maximum time.Duration) (agentrun.Observation, error) {
			return client.Watch(ctx, o, maximum)
		},
		Report: client.Report,
		Grant:  func(o agentwire.Offer) ([]byte, error) { return append([]byte(nil), sealed...), nil },
		Launcher: agentrun.NativeLauncher{
			LauncherPath:   cfg.LauncherPath,
			LauncherSHA256: cfg.LauncherSHA256,
			EnginePath:     cfg.EnginePath,
			ProfileDir:     cfg.ProfileDir,
			Protected:      cfg.Protected,
			RepositoryPath: cfg.RepositoryPath,
			RuntimeDir:     cfg.RuntimeDir,
		},
		AgentID:            "agent",
		Identity:           agentIdentity,
		Instance:           cfg.Instance,
		Binding:            agentwire.Binding{SourceID: "source", RepositoryID: "repo", PolicyIDs: []string{"daily"}},
		NativeRepositoryID: cfg.NativeRepository,
		NativeConfigSHA256: cfg.NativeConfigSHA,
		MaximumMillis:      cfg.MaximumMillis,
		WatchMaximum:       time.Duration(cfg.WatchMaximumMS) * time.Millisecond,
	})
	if e != nil {
		t.Fatal(e)
	}
	if e := runner.Execute(context.Background(), cfg.Offer); e != nil {
		t.Fatal(e)
	}
	t.Log("victim completed without being killed; the parent treats this as a missed kill window")
}

// TestNativeAgentRunRestartsAfterAgentDeathMidRun proves the restart
// acceptance case with real process death: the agent process is killed by
// signal mid-backup, the pinned launcher and engine die with it (PDEATHSIG
// chain), the killed execution stays fenced, the expired lease recovers the
// job into a fresh execution and the restarted agent run completes exactly
// one admitted point for the recovered execution.
func TestNativeAgentRunRestartsAfterAgentDeathMidRun(t *testing.T) {
	f := newSourceLauncher(t)
	ctx := context.Background()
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
	// A short but comfortable lease keeps the victim healthy until the kill;
	// the recovery claim advances the clock past its expiry.
	claim1, e := s.ClaimNextObserved(ctx, admissionAt, 1, 30*time.Second, load.Sample{At: admissionAt, CPU: 20, Memory: 20, IOPressure: 1, NetworkBytesPerSecond: 1, Valid: true})
	must(e)
	must(s.BindAgentDispatch(ctx, claim1, "agent", time.Now().UTC()))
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
	if len(offers) != 1 || claim1.StartBefore.IsZero() || !claim1.StartBeforeKnown || !offers[0].StartBefore.Equal(claim1.StartBefore) {
		t.Fatal("restart agent run lost durable admission")
	}
	offer1 := offers[0]
	claim1, e = s.InspectClaim(ctx, claim1, time.Now().UTC())
	must(e)
	sealed, e := s.SealAgentJobSecret(ctx, claim1, credential.Fingerprint(), binding, filepath.Join(serverKeys, "identity.txt"))
	must(e)
	firstReport := make(chan struct{})
	var reportOnce sync.Once
	client, controllerURL, _ := agentRunController(t, f.l, offer1, s, credential.Fingerprint(), func() { reportOnce.Do(func() { close(firstReport) }) })
	// The fixture guard must release the runtime before the pinned start owns it.
	must(f.guard.Close())
	audit, e := s.AuditStatus(ctx)
	must(e)
	// Victim plumbing: the grant stays in an owner-only file, the age identity
	// in its own key file; everything else is paths, URLs and digests.
	grantFile := filepath.Join(f.l.root, "victim-grant")
	must(os.WriteFile(grantFile, sealed, 0o600))
	launcherPath := os.Getenv("URBACKUPOS_NATIVE_SOURCE_EXEC_BIN")
	victim := agentVictimConfig{
		ControllerURL:     controllerURL,
		ServerCAFile:      filepath.Join(f.l.root, "run-server-ca.pem"),
		ClientCAFile:      filepath.Join(f.l.root, "run-ca", "ca.pem"),
		RequestDirectory:  filepath.Join(f.l.root, "run-request"),
		IdentityFile:      filepath.Join(f.l.root, "run-transport-keys", "identity.txt"),
		CertificateFile:   filepath.Join(f.l.root, "run-issued", "certificate.pem"),
		GrantFile:         grantFile,
		AgentIdentityFile: filepath.Join(agentKeys, "identity.txt"),
		Offer:             offer1,
		LauncherPath:      launcherPath,
		LauncherSHA256:    os.Getenv("URBACKUPOS_NATIVE_SOURCE_EXEC_SHA256"),
		EnginePath:        f.l.bin,
		ProfileDir:        f.profileDir,
		RepositoryPath:    f.l.repo,
		RuntimeDir:        f.directory,
		Protected:         []string{f.l.repo, f.directory, launcherPath, f.l.bin},
		NativeRepository:  nativeConfig.ID,
		NativeConfigSHA:   hex.EncodeToString(digest[:]),
		Instance:          audit.Instance,
		MaximumMillis:     60000,
		WatchMaximumMS:    30000,
	}
	victimRaw, e := json.Marshal(victim)
	must(e)
	victimConfig := filepath.Join(f.l.root, "victim-config.json")
	must(os.WriteFile(victimConfig, victimRaw, 0o600))
	binary, e := os.Executable()
	must(e)
	victimLog, e := os.OpenFile(filepath.Join(f.l.root, "victim.log"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	must(e)
	defer victimLog.Close()
	vctx, vcancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer vcancel()
	cmd := exec.CommandContext(vctx, binary, "-test.run=^TestNativeAgentRunMidRunVictim$", "-test.v", "-test.count=1")
	cmd.Env = append(os.Environ(), "URBACKUPOS_TEST_VICTIM_CONFIG="+victimConfig)
	cmd.Stdout, cmd.Stderr = victimLog, victimLog
	must(cmd.Start())
	select {
	case <-firstReport:
	case <-time.After(60 * time.Second):
		cmd.Process.Kill()
		cmd.Wait()
		t.Fatal("mid-run victim never reported the running backup")
	}
	// The agent process dies mid-backup like a crashed service.
	must(cmd.Process.Kill())
	killErr := cmd.Wait()
	if exitErr, ok := killErr.(*exec.ExitError); ok {
		if status, ok := exitErr.Sys().(syscall.WaitStatus); !ok || !status.Signaled() {
			t.Fatal("mid-run victim was not terminated by a signal", killErr)
		}
	} else {
		t.Fatal("mid-run victim did not die from the kill signal", killErr)
	}
	// The pinned launcher and engine die with the agent (PDEATHSIG chain);
	// nothing of the killed run may survive.
	procAlive := func() bool {
		entries, e := os.ReadDir("/proc")
		if e != nil {
			return true
		}
		for _, entry := range entries {
			if !entry.IsDir() || entry.Name() == "" || entry.Name()[0] < '0' || entry.Name()[0] > '9' {
				continue
			}
			raw, e := os.ReadFile(filepath.Join("/proc", entry.Name(), "cmdline"))
			if e != nil || len(raw) == 0 {
				continue
			}
			for _, arg := range bytes.Split(raw, []byte{0}) {
				if string(arg) == victim.LauncherPath || string(arg) == victim.EnginePath {
					return true
				}
			}
		}
		return false
	}
	stopDeadline := time.Now().Add(15 * time.Second)
	for procAlive() {
		if time.Now().After(stopDeadline) {
			t.Fatal("victim launcher or engine survived the agent death")
		}
		time.Sleep(250 * time.Millisecond)
	}
	// The killed execution never admitted anything: the claim is still held
	// and live, only the silent scanning observation fences completion.
	candidates, e := s.AgentCompletionCandidates(ctx, time.Now().UTC())
	must(e)
	if len(candidates) != 0 {
		t.Fatal("killed agent execution admitted completion before recovery", candidates)
	}
	// After the lease expires, the productive recovery claim clears the dead
	// claim token and preserves the execution identity: reconciling claims
	// inspect only and never re-dispatch the killed execution to an agent.
	recoverAt := admissionAt.Add(31 * time.Second)
	claim2, e := s.ClaimNextObserved(ctx, recoverAt, 1, time.Minute, load.Sample{At: recoverAt, CPU: 20, Memory: 20, IOPressure: 1, NetworkBytesPerSecond: 1, Valid: true})
	must(e)
	if claim2.ID != "job" || claim2.ExecutionID != claim1.ExecutionID || claim2.Attempt != claim1.Attempt || !claim2.Reconciling || claim2.Token == claim1.Token {
		t.Fatal("agent death did not reconcile the killed execution", claim2.Attempt)
	}
	if e := s.BindAgentDispatch(ctx, claim2, "agent", time.Now().UTC()); e == nil {
		t.Fatal("reconciling claim re-dispatched the killed execution to an agent")
	}
	// The controller-side safe-retry transition ends the silent execution
	// (the runner's inspect-only reconcile outcome for a dead agent); the
	// job requeues with bounded backoff.
	must(s.Resolve(ctx, claim2, recoverAt, state.Outcome{JobID: claim2.ID, ExecutionID: claim2.ExecutionID, Status: state.Absent, Quiescent: true}))
	// The requeued job wins a fresh admission with a new execution identity,
	// which the restarted agent process then executes.
	recoverAt2 := recoverAt.Add(2 * time.Second)
	claim3, e := s.ClaimNextObserved(ctx, recoverAt2, 1, time.Minute, load.Sample{At: recoverAt2, CPU: 20, Memory: 20, IOPressure: 1, NetworkBytesPerSecond: 1, Valid: true})
	must(e)
	if claim3.ID != "job" || claim3.ExecutionID == claim1.ExecutionID || claim3.Attempt != claim1.Attempt+1 || claim3.Reconciling || !claim3.StartBeforeKnown {
		t.Fatal("safe retry did not mint a fresh agent execution", claim3.Attempt)
	}
	must(s.BindAgentDispatch(ctx, claim3, "agent", time.Now().UTC()))
	offers3, e := s.AgentOffers(ctx, credential.Fingerprint(), time.Now().UTC())
	must(e)
	if len(offers3) != 1 || offers3[0].ExecutionID != claim3.ExecutionID {
		t.Fatal("re-dispatch did not exclusively offer the fresh execution", offers3)
	}
	offer3 := offers3[0]
	claim3, e = s.InspectClaim(ctx, claim3, time.Now().UTC())
	must(e)
	sealed3, e := s.SealAgentJobSecret(ctx, claim3, credential.Fingerprint(), binding, filepath.Join(serverKeys, "identity.txt"))
	must(e)
	// The restarted agent process runs the fresh retry execution: a fresh
	// runner with a fresh seen-map against the new dispatch.
	restart, e := agentrun.New(agentrun.Config{
		Poll: client.Poll,
		Watch: func(ctx context.Context, o agentwire.Offer, maximum time.Duration) (agentrun.Observation, error) {
			return client.Watch(ctx, o, maximum)
		},
		Report: client.Report,
		Grant:  func(o agentwire.Offer) ([]byte, error) { return append([]byte(nil), sealed3...), nil },
		Launcher: agentrun.NativeLauncher{
			LauncherPath:   victim.LauncherPath,
			LauncherSHA256: victim.LauncherSHA256,
			EnginePath:     f.l.bin,
			ProfileDir:     f.profileDir,
			Protected:      victim.Protected,
			RepositoryPath: f.l.repo,
			RuntimeDir:     f.directory,
		},
		AgentID:            "agent",
		Identity:           mustIdentity(t, agentKeys),
		Instance:           audit.Instance,
		Binding:            agentwire.Binding{SourceID: "source", RepositoryID: "repo", PolicyIDs: []string{"daily"}},
		NativeRepositoryID: nativeConfig.ID,
		NativeConfigSHA256: hex.EncodeToString(digest[:]),
		MaximumMillis:      60000,
		WatchMaximum:       30 * time.Second,
		Manifest:           true,
	})
	must(e)
	must(restart.Execute(ctx, offer3))
	// Exactly one snapshot exists, bound to the recovered execution.
	var points []snapshot
	if e := json.Unmarshal(f.l.run(t, 0, "snapshots"), &points); e != nil {
		t.Fatal("restart snapshot inventory rejected", e)
	}
	points = dataPoints(points)
	if len(points) != 1 {
		t.Fatal("restart produced unexpected snapshot count", len(points))
	}
	if len(points[0].Tags) != 4 {
		t.Fatal("restart snapshot attribution differs")
	}
	parsedInstance, parsedPolicy, parsedJob, parsedExecution, e := backuptags.Parse(points[0].Tags)
	must(e)
	if parsedInstance != audit.Instance || parsedPolicy != "daily" || parsedJob != "job" || parsedExecution != claim3.ExecutionID {
		t.Fatal("restart snapshot identity differs from the recovered execution")
	}
	candidates3, e := s.AgentCompletionCandidates(ctx, time.Now().UTC())
	must(e)
	if len(candidates3) != 1 || candidates3[0].Claim.ExecutionID != claim3.ExecutionID || candidates3[0].Identity != "agent" {
		t.Fatal("fresh execution not enumerated for completion", candidates3)
	}
	completionRuntime := filepath.Join(f.l.root, "restart-completion-runtime")
	must(os.Mkdir(completionRuntime, 0o700))
	must(os.Mkdir(filepath.Join(completionRuntime, "tmp"), 0o700))
	verifier, e := native.OpenAgentCompletion(ctx, native.Config{Store: s, Binary: f.l.bin, RuntimeDirectory: completionRuntime, VaultIdentity: filepath.Join(serverKeys, "identity.txt"), Bindings: []native.Binding{{PolicyID: "daily", SourceID: "source", RepositoryID: "repo", NativeRepositoryID: nativeConfig.ID, NativeConfigSHA256: hex.EncodeToString(digest[:]), SourcePath: f.plan.Profile.Root, RepositoryPath: f.l.repo, Password: state.VaultReference{ID: "repository-password", Version: 1}}}})
	must(e)
	completed, e := verifier.VerifyCompletion(ctx, claim3, false)
	must(e)
	verified := completed.Data
	if len(verified.SnapshotID) != 64 || verified.SnapshotID != points[0].ID {
		t.Fatal("completion owner verified a different snapshot")
	}
	must(s.ResolveAgentCompletion(ctx, claim3, time.Now().UTC(), state.Outcome{JobID: claim3.ID, ExecutionID: claim3.ExecutionID, Status: state.Committed, Reference: verified.SnapshotID, Quiescent: true}, completed.Evidence()))
	must(verifier.Close())
	inventory, e := s.Inventory(ctx)
	if e != nil || len(inventory) != 1 || inventory[0].State != "succeeded" || inventory[0].Reference != verified.SnapshotID {
		t.Fatal("restart did not resolve the recovered agent job", e, inventory)
	}
	if entries, e := os.ReadDir(filepath.Join(f.l.repo, "locks")); e != nil || len(entries) != 0 {
		t.Fatal("unexpected native locks after the restart", e, entries)
	}
	f.l.run(t, 0, "check", "--read-data")
	t.Logf("agent restart chain: victim killed mid-backup, launcher and engine died with it, reconciling preserved the killed execution, safe retry minted execution %s and exactly one admitted point", shortExecution(claim3.ExecutionID))
	t.Log("actual agent run: real process death mid-backup, silent killed execution fenced and never re-dispatched, fresh retry execution completed, verified and committed by the server-side owner; not the product restore path")
}

func mustIdentity(t *testing.T, agentKeys string) string {
	t.Helper()
	identity, e := secrets.ReadIdentity(filepath.Join(agentKeys, "identity.txt"))
	if e != nil {
		t.Fatal(e)
	}
	return identity
}

func shortExecution(execution string) string {
	if len(execution) <= 12 {
		return execution
	}
	return execution[:12]
}
