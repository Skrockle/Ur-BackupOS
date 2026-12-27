//go:build linux && amd64

package nativelab

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"ur-backupos/internal/access"
	"ur-backupos/internal/agentwire"
	"ur-backupos/internal/backuptags"
	native "ur-backupos/internal/restic"
	"ur-backupos/internal/secrets"
	"ur-backupos/internal/sourcemanifest"
	"ur-backupos/internal/state"
)

func TestNativeAgentCompletionVerifiesSnapshotAndResolvesJob(t *testing.T) {
	testNativeAgentCompletion(t, false)
}

func TestNativeAgentCompletionRejectsIncompleteSelection(t *testing.T) {
	testNativeAgentCompletion(t, true)
}

func testNativeAgentCompletion(t *testing.T, omit bool) {
	t.Helper()
	f := newLab(t)
	ctx := context.Background()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	s, e := state.Initialize(ctx, filepath.Join(f.root, "completion-controller"))
	must(e)
	defer s.Close()
	for _, e := range []error{s.CreateSource(ctx, state.Source{ID: "source", Kind: "linux"}), s.CreateTarget(ctx, state.Target{ID: "repo", Kind: "local"}), s.CreatePolicy(ctx, state.Policy{ID: "daily", SourceID: "source", TargetID: "repo"}), s.Enqueue(ctx, state.Job{ID: "job", PolicyID: "daily"})} {
		must(e)
	}
	serverKeys := filepath.Join(f.root, "completion-keys")
	must(secrets.InitializeIdentity(serverKeys))
	must(s.InitializeVault(ctx, state.LocalVaultCaller(), filepath.Join(serverKeys, "recipient.txt")))
	// The shared vault consumer rejects CR/LF/NUL; store the bare password.
	must(s.PutVaultSecret(ctx, state.LocalVaultCaller(), state.VaultSecret{ID: "repository-password", SourceID: "source", RepositoryID: "repo", Purpose: "restic-password"}, 0, f.password[:64]))
	f.run(t, 0, "init", "--repository-version", "2")
	// The bounded verification runtime is provisioned explicitly; Open never
	// initializes or migrates it.
	runtimeDir := filepath.Join(f.root, "completion-runtime")
	must(os.Mkdir(runtimeDir, 0o700))
	must(os.Mkdir(filepath.Join(runtimeDir, "tmp"), 0o700))
	claim, e := s.ClaimNext(ctx, time.Now().UTC(), 1, time.Minute)
	must(e)
	// A bound agent identity with a recorded dispatch is the admission basis
	// of the evidence contract.
	ca := issueNetworkCertificate(t, nil, 910, false)
	certificate := issueNetworkCertificate(t, &ca, 911, false)
	certificateRoots := x509.NewCertPool()
	certificateRoots.AddCert(ca.parsed)
	credential, e := access.VerifyClientCertificate(certificate.parsed, certificateRoots, nil, time.Now().UTC())
	must(e)
	token, e := s.InviteIdentity(ctx, access.Principal{ID: "agent", Role: access.Agent, SourceIDs: []string{"source"}, RepositoryIDs: []string{"repo"}}, credential, time.Now().UTC())
	must(e)
	_, e = s.EnrollIdentity(ctx, token, credential, time.Now().UTC())
	must(e)
	must(s.BindAgentDispatch(ctx, claim, "agent", time.Now().UTC()))
	source := filepath.Join(f.root, "source")
	const kept, required = "synthetic-agent-completion", "second independently expected file"
	must(os.WriteFile(filepath.Join(source, "kept.txt"), []byte(kept), 0o600))
	must(os.WriteFile(filepath.Join(source, "expected.txt"), []byte(required), 0o600))
	audit, e := s.AuditStatus(ctx)
	must(e)
	// A real engine run of the bound execution identity: exactly the tags,
	// hostname and path the independent verifier binds to. The launcher and
	// secret-delivery path is covered by the agent grant lab test.
	backupTags, e := backuptags.New(audit.Instance, "daily", claim.ID, claim.ExecutionID)
	must(e)
	args := []string{"backup", "--host", "source"}
	if omit {
		args = append(args, "--exclude", filepath.Join(source, "expected.txt"))
	}
	for _, tag := range backupTags {
		args = append(args, "--tag", tag)
	}
	f.run(t, 0, append(args, "--", source)...)
	var repoConfig struct {
		ID      string `json:"id"`
		Version int    `json:"version"`
	}
	must(json.Unmarshal(f.run(t, 0, "cat", "config"), &repoConfig))
	// The independent expectation: the launcher manifest of the full source,
	// recorded before the engine ran.
	manifestID := backupLauncherManifest(t, f, audit.Instance, claim, source, repoConfig.ID)
	rawConfig, e := os.ReadFile(filepath.Join(f.repo, "config"))
	must(e)
	configSum := sha256.Sum256(rawConfig)
	verifier, e := openNativeAgentCompletion(s, f, runtimeDir, serverKeys, repoConfig.ID, hex.EncodeToString(configSum[:]), source)
	must(e)
	defer func() {
		if err := verifier.Close(); err != nil {
			t.Error(err)
		}
	}()
	verified, e := verifier.Verify(ctx, claim)
	must(e)
	if len(verified.SnapshotID) != 64 || verified.SnapshotDigest == "" {
		t.Fatal("verified snapshot identity withheld")
	}
	// The native identity is valid in both cases. In the negative case
	// prove that the real point omitted an independently expected file,
	// and that a recorded ended status alone still enumerates it.
	if omit {
		control := filepath.Join(f.root, "partial-control")
		must(os.Mkdir(control, 0o700))
		f.run(t, 0, "restore", verified.SnapshotID+":"+source, "--target", control, "--verify", "--overwrite", "never")
		if data, err := os.ReadFile(filepath.Join(control, "kept.txt")); err != nil || string(data) != kept {
			t.Fatal("native point did not restore the kept test file", err)
		}
		if _, err := os.Lstat(filepath.Join(control, "expected.txt")); !os.IsNotExist(err) {
			t.Fatal("native point did not omit the required test file", err)
		}
		report, err := json.Marshal(agentwire.Status{ProtocolVersion: agentwire.Version, JobID: claim.ID, ExecutionID: claim.ExecutionID, Sequence: 1, Phase: "ended"})
		must(err)
		must(s.RecordAgentStatus(ctx, credential.Fingerprint(), report, time.Now().UTC()))
		candidates, err := s.AgentCompletionCandidates(ctx, time.Now().UTC())
		if err != nil || len(candidates) != 1 || candidates[0].Claim.ExecutionID != claim.ExecutionID {
			t.Fatal("partial point was not eligible at the old observation boundary", err)
		}
		// The launcher manifest names the omitted file: the exact comparison
		// refuses the partial point and no evidence exists to resolve it.
		if result, err := verifier.VerifyCompletion(ctx, claim, false); !errors.Is(err, native.ErrIdentity) || result != (native.VerifiedAgentManifest{}) {
			t.Fatal("partial point matched its launcher manifest", err)
		}
	}
	entry := func(path, contents string) native.AgentSelectionEntry {
		hash := sha256.Sum256([]byte(contents))
		return native.AgentSelectionEntry{Path: path, Kind: "file", Size: uint64(len(contents)), ContentSHA256: hex.EncodeToString(hash[:])}
	}
	selection := native.AgentSelection{Format: 1, Instance: audit.Instance, JobID: claim.ID, ExecutionID: claim.ExecutionID, PolicyID: "daily", SourceID: "source", RepositoryID: "repo", NativeRepositoryID: repoConfig.ID, Entries: []native.AgentSelectionEntry{entry("expected.txt", required), entry("kept.txt", kept)}}
	proof, e := verifier.VerifySelection(ctx, claim, selection)
	if omit {
		if !errors.Is(e, native.ErrIdentity) || proof != (native.AgentSelectionVerification{}) {
			t.Fatal("native partial snapshot was not rejected by independent selection", e)
		}
		inventory, e := s.Inventory(ctx)
		if e != nil || len(inventory) != 1 || inventory[0].State != "running" || inventory[0].Reference != "" {
			t.Fatal("selection rejection changed the protected job", e)
		}
		t.Log("actual native partial snapshot with ended rejected against independent expected file inventory")
		return
	}
	if e != nil || proof.Snapshot != verified || len(proof.SelectionDigest) != 64 {
		t.Fatal("complete native contents were not verified", e)
	}
	completed, e := verifier.VerifyCompletion(ctx, claim, false)
	must(e)
	if completed.Data != verified || completed.Manifest.SnapshotID != manifestID || completed.Entries < 2 {
		t.Fatal("launcher manifest evidence differs", completed)
	}
	// A second manifest snapshot of the same execution is ambiguous: fenced.
	second := backupLauncherManifest(t, f, audit.Instance, claim, source, repoConfig.ID)
	if result, err := verifier.VerifyCompletion(ctx, claim, false); err == nil || result != (native.VerifiedAgentManifest{}) {
		t.Fatal("duplicate manifest snapshots were accepted", err)
	}
	f.run(t, 0, "forget", second)
	foreign := selection
	foreign.ExecutionID = strings.Repeat("9", 32)
	if result, err := verifier.VerifySelection(ctx, claim, foreign); !errors.Is(err, native.ErrIdentity) || result != (native.AgentSelectionVerification{}) {
		t.Fatal("foreign execution expectation was not refused", err)
	}
	canceled, stop := context.WithCancel(ctx)
	stop()
	if result, err := verifier.VerifySelection(canceled, claim, selection); err == nil || result != (native.AgentSelectionVerification{}) {
		t.Fatal("canceled operation returned a selection observation", err)
	}
	selection.Entries[1] = entry("kept.txt", strings.Repeat("x", len(kept)))
	if result, err := verifier.VerifySelection(ctx, claim, selection); !errors.Is(err, native.ErrIdentity) || result != (native.AgentSelectionVerification{}) {
		t.Fatal("different contents of identical size were not refused", err)
	}
	// A foreign execution identity in the same repository is never adopted.
	foreignTags, e := backuptags.New(audit.Instance, "daily", claim.ID, strings.Repeat("9", 32))
	must(e)
	foreignArgs := []string{"backup", "--host", "source"}
	for _, tag := range foreignTags {
		foreignArgs = append(foreignArgs, "--tag", tag)
	}
	f.run(t, 0, append(foreignArgs, "--", source)...)
	again, e := verifier.Verify(ctx, claim)
	must(e)
	if again.SnapshotID != verified.SnapshotID {
		t.Fatal("foreign snapshot adopted into the verified identity")
	}
	// A stale native lock blocks instead of committing.
	must(os.WriteFile(filepath.Join(f.repo, "locks", "stale"), []byte("synthetic"), 0o600))
	if _, e = verifier.Verify(ctx, claim); e == nil {
		t.Fatal("native locks present did not block verification")
	}
	must(os.Remove(filepath.Join(f.repo, "locks", "stale")))
	// The evidence contract fences a verified snapshot without the terminal
	// process-end observation: a silent partial run never commits.
	if e = s.ResolveAgentCompletion(ctx, claim, time.Now().UTC(), state.Outcome{JobID: claim.ID, ExecutionID: claim.ExecutionID, Status: state.Committed, Reference: verified.SnapshotID, Quiescent: true}, completed.Evidence()); e == nil {
		t.Fatal("silent agent run committed without the terminal ended observation")
	}
	silent, e := s.Inventory(ctx)
	if e != nil || len(silent) != 1 || silent[0].State != "running" || silent[0].Reference != "" {
		t.Fatal("fenced silent run changed job state or minted a reference", e, silent)
	}
	// The terminal process-end observation admits the verified commit.
	terminal := agentwire.Status{ProtocolVersion: agentwire.Version, JobID: claim.ID, ExecutionID: claim.ExecutionID, Sequence: 1, Phase: "ended"}
	encoded, e := json.Marshal(terminal)
	must(e)
	must(s.RecordAgentStatus(ctx, credential.Fingerprint(), encoded, time.Now().UTC()))
	if e = s.ResolveAgentCompletion(ctx, claim, time.Now().UTC(), state.Outcome{JobID: claim.ID, ExecutionID: claim.ExecutionID, Status: state.Committed, Reference: verified.SnapshotID, Quiescent: true}, completed.Evidence()); e != nil {
		t.Fatal(e)
	}
	inventory, e := s.Inventory(ctx)
	if e != nil || len(inventory) != 1 || inventory[0].State != "succeeded" || inventory[0].Reference != verified.SnapshotID {
		t.Fatal("verified agent job was not resolved", e, inventory)
	}
	if entries, e := os.ReadDir(filepath.Join(f.repo, "locks")); e != nil || len(entries) != 0 {
		t.Fatal("unexpected native locks after resolve", e, entries)
	}
	f.run(t, 0, "check", "--read-data")
	t.Log("actual engine read-only verification of one bound execution identity with raw snapshot digest, absent native locks and the evidence-contract admission: silence fences, the terminal ended observation resolves through ResolveAgentCompletion; stale locks and foreign snapshots block instead of committing")
}

func openNativeAgentCompletion(s *state.Store, f nativeLab, runtimeDir, serverKeys, repositoryID, configDigest, source string) (*native.AgentCompletion, error) {
	return native.OpenAgentCompletion(context.Background(), native.Config{Store: s, Binary: f.bin, RuntimeDirectory: runtimeDir, VaultIdentity: filepath.Join(serverKeys, "identity.txt"), Bindings: []native.Binding{{PolicyID: "daily", SourceID: "source", RepositoryID: "repo", NativeRepositoryID: repositoryID, NativeConfigSHA256: configDigest, SourcePath: source, RepositoryPath: f.repo, Password: state.VaultReference{ID: "repository-password", Version: 1}}}})
}

// backupLauncherManifest writes the launcher manifest of the whole source for
// the claim's execution and backs it up with the manifest attribution, exactly
// like the launcher's manifest mode does. It returns the native snapshot ID.
func backupLauncherManifest(t *testing.T, f nativeLab, instance string, claim state.Claim, source, nativeID string) string {
	t.Helper()
	root, e := os.OpenRoot(source)
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	entries, e := sourcemanifest.BuildSelection(root.FS(), []string{"."}, nil)
	if e != nil {
		t.Fatal(e)
	}
	// Like the launcher, back up the file by its name relative to the working
	// directory, so the point holds it as the only root node.
	name := "source-manifest-" + claim.ExecutionID
	_ = os.Remove(filepath.Join(f.root, name))
	file, e := os.OpenFile(filepath.Join(f.root, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if e != nil {
		t.Fatal(e)
	}
	header := sourcemanifest.Binding{Instance: instance, JobID: claim.ID, ExecutionID: claim.ExecutionID, PolicyID: claim.PolicyID, SourceID: "source", RepositoryID: "repo", NativeRepositoryID: nativeID}
	if e = sourcemanifest.Write(file, header, entries); e != nil || file.Close() != nil {
		t.Fatal("manifest write failed", e)
	}
	tags, e := backuptags.NewManifest(instance, claim.PolicyID, claim.ID, claim.ExecutionID)
	if e != nil {
		t.Fatal(e)
	}
	args := []string{"backup", "--host", "source"}
	for _, tag := range tags {
		args = append(args, "--tag", tag)
	}
	summary, e := parseSummary(f.run(t, 0, append(args, "--", name)...))
	if e != nil {
		t.Fatal(e)
	}
	return summary.SnapshotID
}
