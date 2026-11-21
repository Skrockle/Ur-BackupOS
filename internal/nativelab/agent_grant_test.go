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
	"reflect"
	"testing"
	"time"
	"ur-backupos/internal/access"
	"ur-backupos/internal/agentbinding"
	"ur-backupos/internal/agentgrant"
	"ur-backupos/internal/agentwire"
	"ur-backupos/internal/load"
	"ur-backupos/internal/secrets"
	"ur-backupos/internal/sourceexec"
	"ur-backupos/internal/state"
)

func TestNativeAgentGrantVaultDispatchRecipientAndPasswordPipe(t *testing.T) {
	f := newSourceLauncher(t)
	ctx := context.Background()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	s, e := state.Initialize(ctx, filepath.Join(f.l.root, "grant-controller"))
	must(e)
	defer s.Close()
	for _, e := range []error{s.CreateSource(ctx, state.Source{ID: "source", Kind: "linux"}), s.CreateTarget(ctx, state.Target{ID: "repo", Kind: "local"}), s.CreatePolicy(ctx, state.Policy{ID: "daily", SourceID: "source", TargetID: "repo"}), s.Enqueue(ctx, state.Job{ID: "job", PolicyID: "daily"})} {
		must(e)
	}
	serverKeys := filepath.Join(f.l.root, "vault-keys")
	agentKeys := filepath.Join(f.l.root, "agent-keys")
	must(secrets.InitializeIdentity(serverKeys))
	must(secrets.InitializeIdentity(agentKeys))
	must(s.InitializeVault(ctx, state.LocalVaultCaller(), filepath.Join(serverKeys, "recipient.txt")))
	must(s.PutVaultSecret(ctx, state.LocalVaultCaller(), state.VaultSecret{ID: "repository-password", SourceID: "source", RepositoryID: "repo", Purpose: "restic-password"}, 0, f.l.password))
	ca := issueNetworkCertificate(t, nil, 800, false)
	certificate := issueNetworkCertificate(t, &ca, 801, false)
	roots := x509.NewCertPool()
	roots.AddCert(ca.parsed)
	credential, e := access.VerifyClientCertificate(certificate.parsed, roots, nil, time.Now())
	must(e)
	token, e := s.InviteIdentity(ctx, access.Principal{ID: "agent", Role: access.Agent, SourceIDs: []string{"source"}, RepositoryIDs: []string{"repo"}}, credential, time.Now().UTC())
	must(e)
	_, e = s.EnrollIdentity(ctx, token, credential, time.Now().UTC())
	must(e)
	admissionAt := time.Now().UTC()
	must(s.CreateJobPool(ctx, state.LocalVaultCaller(), state.JobPool{ID: "grant-pool", Zone: "UTC", Hour: admissionAt.Hour(), Minute: admissionAt.Minute(), WindowMinutes: 5, MaxParallel: 1, CPU: 75, Memory: 85, IOPressure: 10, NetworkMbps: 800, StartGapSeconds: 5, PolicyIDs: []string{"daily"}}))
	admissionAt = time.Now().UTC()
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
	bundle := filepath.Join(f.l.root, "grant-binding")
	must(agentbinding.Initialize(bundle, []agentbinding.Registration{{AgentID: "agent", PolicyID: "daily", SourceID: "source", RepositoryID: "repo", SecretID: "repository-password", SecretVersion: 1, RecipientFile: filepath.Join(agentKeys, "recipient.txt"), NativeRepositoryID: nativeConfig.ID, NativeConfigSHA256: hex.EncodeToString(digest[:])}}))
	registry, e := agentbinding.Open(bundle)
	must(e)
	binding, e := registry.Lookup("agent", "daily")
	must(e)
	offers, e := s.AgentOffers(ctx, credential.Fingerprint(), time.Now().UTC())
	must(e)
	if len(offers) != 1 || claim.StartBefore.IsZero() || !claim.StartBeforeKnown || !offers[0].StartBefore.Equal(claim.StartBefore) {
		t.Fatal("native grant lost durable admission")
	}
	f.plan.Offer = offers[0]
	f.plan.StartBefore = claim.StartBefore
	claim, e = s.InspectClaim(ctx, claim, time.Now().UTC())
	must(e)
	sealed, e := s.SealAgentJobSecret(ctx, claim, credential.Fingerprint(), binding, filepath.Join(serverKeys, "identity.txt"))
	must(e)
	identity, e := secrets.ReadIdentity(filepath.Join(agentKeys, "identity.txt"))
	must(e)
	password, e := agentgrant.Open(sealed, identity, f.plan.Offer, "agent", nativeConfig.ID, hex.EncodeToString(digest[:]), time.Now().UTC())
	must(e)
	defer clear(password)
	reader, writer, e := os.Pipe()
	must(e)
	defer reader.Close()
	_, e = writer.Write(password)
	must(e)
	must(writer.Close())
	clear(password)
	want, e := manifest(f.plan.Profile.Root)
	must(e)
	for path := range want {
		if path == "cache" || len(path) > 6 && path[:6] == "cache/" {
			delete(want, path)
		}
	}
	original := f.l.password
	f.l.password = []byte("synthetic-wrong-unused-original-pipe")
	marker := bytes.TrimSpace(original)
	if len(marker) == 0 {
		t.Fatal("missing synthetic password marker")
	}
	c, control, done := f.command(t, func(cmd *exec.Cmd) {
		for _, values := range [][]string{cmd.Args, cmd.Environ()} {
			for _, value := range values {
				if bytes.Contains([]byte(value), marker) {
					t.Fatal("password in native launcher arguments or environment")
				}
			}
		}
		cmd.ExtraFiles[2] = reader
	})
	f.l.password = original
	feedCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	feedDone := make(chan error, 1)
	go func() {
		feedDone <- sourceexec.Feed(feedCtx, control, f.plan, func() (agentwire.Offer, error) { return f.plan.Offer, nil })
	}()
	launcherWait(t, done, 0)
	cancel()
	<-feedDone
	if bytes.Contains(c.out.Bytes(), marker) || bytes.Contains(c.stderr.Bytes(), marker) {
		t.Fatal("password in native launcher stdout or stderr")
	}
	summary, e := parseSummary(c.out.Bytes())
	must(e)
	target := filepath.Join(f.l.root, "grant-restore")
	must(os.Rename(f.plan.Profile.Root, filepath.Join(f.l.root, "source-hidden")))
	f.l.run(t, 0, "restore", summary.SnapshotID+":"+f.plan.Profile.Root, "--target", target, "--verify", "--overwrite", "never")
	got, e := manifest(target)
	must(e)
	if !reflect.DeepEqual(want, got) {
		t.Fatal("recipient-bound password did not yield correct restore")
	}
	current, e := s.InspectClaim(ctx, claim, time.Now().UTC())
	must(e)
	if current.State != "running" || current.ExecutionID != claim.ExecutionID || !current.StartBeforeKnown || !current.StartBefore.Equal(f.plan.StartBefore) {
		t.Fatal("grant fabricated job completion")
	}
	f.l.run(t, 0, "check", "--read-data")
	t.Log("actual durable finite pool admission (synthetic load sample)/Vault/dispatch/opaque registry/age recipient/password pipe/source launcher backup and isolated restore; controller claim remains protected, no fabricated commit")
}
