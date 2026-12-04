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
	"path/filepath"
	"testing"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/agentbinding"
	"ur-backupos/internal/agentrun"
	"ur-backupos/internal/agentwire"
	"ur-backupos/internal/backuptags"
	"ur-backupos/internal/load"
	"ur-backupos/internal/secrets"
	"ur-backupos/internal/sourceexec"
	"ur-backupos/internal/sourcemanifest"
	"ur-backupos/internal/state"
)

// TestNativeAgentRunWritesManifestBeforeData runs the real agent chain with
// the manifest opt-in: one grant, two pinned launcher starts with the same
// delivered password, a role-tagged manifest snapshot first and the data
// snapshot second. The claim stays running; completion stays with the
// server-side owner (step 3).
func TestNativeAgentRunWritesManifestBeforeData(t *testing.T) {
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
	if len(offers) != 1 {
		t.Fatal("agent manifest run lost durable admission")
	}
	offer := offers[0]
	claim, e = s.InspectClaim(ctx, claim, time.Now().UTC())
	must(e)
	sealed, e := s.SealAgentJobSecret(ctx, claim, credential.Fingerprint(), binding, filepath.Join(serverKeys, "identity.txt"))
	must(e)
	agentIdentity, e := secrets.ReadIdentity(filepath.Join(agentKeys, "identity.txt"))
	must(e)
	client, _, reports := agentRunController(t, f.l, offer, s, credential.Fingerprint())
	must(f.guard.Close())
	audit, e := s.AuditStatus(ctx)
	must(e)
	grants := 0
	runner, e := agentrun.New(agentrun.Config{
		Poll: client.Poll,
		Watch: func(ctx context.Context, o agentwire.Offer, maximum time.Duration) (agentrun.Observation, error) {
			return client.Watch(ctx, o, maximum)
		},
		Report: client.Report,
		Grant: func(o agentwire.Offer) ([]byte, error) {
			grants++
			return append([]byte(nil), sealed...), nil
		},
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
	if grants != 1 {
		t.Fatal("two launcher starts fetched more than one grant", grants)
	}
	current, e := s.InspectClaim(ctx, claim, time.Now().UTC())
	must(e)
	if current.State != "running" || current.ExecutionID != claim.ExecutionID {
		t.Fatal("agent manifest run fabricated job completion")
	}
	if *reports < 2 {
		t.Fatal("agent manifest run status reports missing")
	}
	plan := f.plan
	plan.Instance = audit.Instance
	plan.Offer = offer
	plan.NativeRepositoryID = nativeConfig.ID
	manifestSnapshot, header, entries := manifestPoint(t, f, plan)
	if header.Instance != audit.Instance || header.ExecutionID != claim.ExecutionID || header.JobID != "job" || header.NativeRepositoryID != nativeConfig.ID {
		t.Fatal("agent manifest header differs", header)
	}
	dataTags, e := backuptags.New(audit.Instance, "daily", "job", claim.ExecutionID)
	must(e)
	var data []snapshot
	for _, point := range labPoints(t, f) {
		if point.ID != manifestSnapshot.ID {
			data = append(data, point)
		}
	}
	if len(data) != 1 || len(data[0].Tags) != 4 {
		t.Fatal("expected exactly one data snapshot", len(data))
	}
	for i, tag := range dataTags {
		if data[0].Tags[i] != tag {
			t.Fatal("data snapshot attribution differs", data[0].Tags)
		}
	}
	times := map[string]time.Time{}
	var listed []struct {
		ID   string    `json:"id"`
		Time time.Time `json:"time"`
	}
	must(json.Unmarshal(f.l.run(t, 0, "snapshots"), &listed))
	for _, p := range listed {
		times[p.ID] = p.Time
	}
	if !times[manifestSnapshot.ID].Before(times[data[0].ID]) {
		t.Fatal("manifest snapshot was not written before the data snapshot")
	}
	if e := sourcemanifest.Compare(entries, pointEntries(t, f, data[0].ID, f.plan.Profile.Root)); e != nil {
		t.Fatal("agent data point differs from its manifest", e)
	}
	if _, e := os.Lstat(filepath.Join(f.directory, sourceexec.ManifestName(plan))); !os.IsNotExist(e) {
		t.Fatal("agent manifest file survived", e)
	}
	if entries, e := os.ReadDir(filepath.Join(f.l.repo, "locks")); e != nil || len(entries) != 0 {
		t.Fatal("unexpected native locks after the agent run", e, entries)
	}
	f.l.run(t, 0, "check", "--read-data")
	t.Log("actual agent run with manifest opt-in: one grant, manifest launcher start then data start with the same delivered password, role-tagged manifest before the data point, exact match, no commit")
}
