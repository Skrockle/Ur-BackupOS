// Package agentprov provisions one single-host agent backup path: private
// directories, transport and grant keys, the vault with a fresh repository
// password, a native restic repository, the agent registry and the source
// profile. It prints no secret value. The state must not be served at the
// same time (exclusive local state access).
package agentprov

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"ur-backupos/internal/agentbinding"
	"ur-backupos/internal/agentwire"
	"ur-backupos/internal/identifiers"
	"ur-backupos/internal/nativeexec"
	"ur-backupos/internal/secrets"
	"ur-backupos/internal/sourceprofile"
	"ur-backupos/internal/state"
)

var ErrProvision = errors.New("agent provisioning rejected")

const secretID = "repository-password"

// Engine runs the pinned engine with the repository password on descriptor 3.
// It exists so tests can replace the real restic process.
type Engine func(ctx context.Context, dir string, args []string, password []byte) ([]byte, error)

type Options struct {
	StateDir   string // existing state directory, not served right now
	Base       string // new private directory below which everything is created
	Engine     string // pinned engine binary owned by the process user
	Launcher   string // pinned source launcher binary
	SourceRoot string // absolute directory to back up
	Exclude    []string
	PolicyID   string
	AgentID    string // default "agent-" + source
	Controller string // https URL for the agent configuration
	Run        Engine // default: real engine process
	SkipPin    bool   // tests only: do not compare the engine digest
}

type Result struct {
	AgentID            string `json:"agent_id"`
	Instance           string `json:"instance"`
	NativeRepositoryID string `json:"native_repository_id"`
	NativeConfigSHA256 string `json:"native_config_sha256"`
	LauncherSHA256     string `json:"launcher_sha256"`
	ServerConfig       any    `json:"server_config"`
	AgentConfig        any    `json:"agent_config"`
}

func sha256File(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

func realEngine(ctx context.Context, dir string, args []string, password []byte) ([]byte, error) {
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + dir, "TMPDIR=" + filepath.Join(dir, "tmp"), "GOMAXPROCS=2"}
	cmd.ExtraFiles = []*os.File{r}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var out, errBuf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errBuf
	if err = cmd.Start(); err != nil {
		w.Close()
		return nil, err
	}
	_, _ = w.Write(append(append([]byte(nil), password...), '\n'))
	w.Close()
	if err = cmd.Wait(); err != nil {
		return nil, ErrProvision
	}
	if bytes.Contains(out.Bytes(), password) || bytes.Contains(errBuf.Bytes(), password) {
		return nil, ErrProvision
	}
	return out.Bytes(), nil
}

func mkdirs(paths ...string) error {
	for _, p := range paths {
		if err := os.Mkdir(p, 0o700); err != nil {
			return ErrProvision
		}
	}
	return nil
}

// Provision runs all steps; on any error it stops and leaves the new base
// directory for inspection. It never overwrites an existing base.
func Provision(ctx context.Context, o Options) (res Result, err error) {
	if !filepath.IsAbs(o.StateDir) || !filepath.IsAbs(o.Base) || !filepath.IsAbs(o.Engine) || !filepath.IsAbs(o.Launcher) || !filepath.IsAbs(o.SourceRoot) || !identifiers.Valid(o.PolicyID) {
		return res, ErrProvision
	}
	if o.AgentID == "" {
		o.AgentID = "agent-" + o.PolicyID
	}
	if !identifiers.Valid(o.AgentID) || !strings.HasPrefix(o.Controller, "https://") {
		return res, ErrProvision
	}
	run := o.Run
	if run == nil {
		run = realEngine
	}
	if !o.SkipPin {
		if d, e := sha256File(o.Engine); e != nil || d != nativeexec.ResticLinuxAMD64Digest {
			return res, ErrProvision
		}
	}
	launcherDigest, e := sha256File(o.Launcher)
	if e != nil {
		return res, ErrProvision
	}
	store, e := state.Open(ctx, o.StateDir)
	if e != nil {
		return res, ErrProvision
	}
	defer func() { err = errors.Join(err, store.Close()) }()
	snap, e := store.Snapshot(ctx)
	if e != nil {
		return res, ErrProvision
	}
	var source, repository string
	for _, p := range snap.Policies {
		if p.ID == o.PolicyID {
			source, repository = p.SourceID, p.TargetID
		}
	}
	if source == "" {
		return res, ErrProvision
	}
	if err = os.Mkdir(o.Base, 0o700); err != nil {
		return res, ErrProvision
	}
	sub := func(n string) string { return filepath.Join(o.Base, n) }
	keysServer, keysAgent, repo, profileDir, registry := sub("keys-server"), sub("keys-agent"), sub("repo"), sub("source-profile"), sub("registry")
	agentRuntime, serverRuntime, tmp := sub("agent-runtime"), sub("server-runtime"), sub("tmp")
	if err = mkdirs(agentRuntime, serverRuntime, tmp, filepath.Join(agentRuntime, "tmp"), filepath.Join(serverRuntime, "tmp")); err != nil {
		return res, err
	}
	if err = errors.Join(secrets.InitializeIdentity(keysServer), secrets.InitializeIdentity(keysAgent)); err != nil {
		return res, ErrProvision
	}
	caller := state.LocalVaultCaller()
	if err = store.InitializeVault(ctx, caller, filepath.Join(keysServer, "recipient.txt")); err != nil {
		return res, ErrProvision
	}
	seed := make([]byte, 32)
	if _, err = rand.Read(seed); err != nil {
		return res, ErrProvision
	}
	password := make([]byte, 64)
	hex.Encode(password, seed)
	defer clear(password)
	if err = store.PutVaultSecret(ctx, caller, state.VaultSecret{ID: secretID, SourceID: source, RepositoryID: repository, Purpose: "restic-password"}, 0, password); err != nil {
		return res, ErrProvision
	}
	if _, err = run(ctx, o.Base, []string{o.Engine, "--repo", repo, "--password-file", "/proc/self/fd/3", "--json", "--no-cache", "init", "--repository-version", "2"}, password); err != nil {
		return res, ErrProvision
	}
	configDigest, e := sha256File(filepath.Join(repo, "config"))
	if e != nil {
		return res, ErrProvision
	}
	raw, err := run(ctx, o.Base, []string{o.Engine, "--repo", repo, "--password-file", "/proc/self/fd/3", "--json", "--no-cache", "cat", "config"}, password)
	if err != nil {
		return res, ErrProvision
	}
	var nc struct {
		ID string `json:"id"`
	}
	if e = json.Unmarshal(raw, &nc); e != nil || len(nc.ID) != 64 {
		return res, ErrProvision
	}
	if _, e = hex.DecodeString(nc.ID); e != nil {
		return res, ErrProvision
	}
	reg := agentbinding.Registration{AgentID: o.AgentID, PolicyID: o.PolicyID, SourceID: source, RepositoryID: repository, SecretID: secretID, SecretVersion: 1, RecipientFile: filepath.Join(keysAgent, "recipient.txt"), NativeRepositoryID: nc.ID, NativeConfigSHA256: configDigest}
	if err = agentbinding.Initialize(registry, []agentbinding.Registration{reg}); err != nil {
		return res, ErrProvision
	}
	prof := sourceprofile.Profile{Format: 1, PolicyID: o.PolicyID, SourceID: source, RepositoryID: repository, Root: o.SourceRoot, Consistency: "live-files", ExplicitLive: true, Paths: []string{"."}, ExcludePaths: o.Exclude}
	binding := agentwire.Binding{SourceID: source, RepositoryID: repository, PolicyIDs: []string{o.PolicyID}}
	if err = sourceprofile.Initialize(profileDir, prof, binding, []string{repo, agentRuntime, o.Launcher, o.Engine}); err != nil {
		return res, ErrProvision
	}
	audit, e := store.AuditStatus(ctx)
	if e != nil {
		return res, ErrProvision
	}
	res = Result{AgentID: o.AgentID, Instance: audit.Instance, NativeRepositoryID: nc.ID, NativeConfigSHA256: configDigest, LauncherSHA256: launcherDigest}
	res.ServerConfig = map[string]any{
		"agent_dispatch": map[string]any{"registry_directory": registry, "workers": 1, "poll_millis": 500, "lease_millis": 10000, "max_run_millis": 600000, "vault_identity": filepath.Join(keysServer, "identity.txt")},
		"agent_completion": map[string]any{"binary": o.Engine, "runtime_directory": serverRuntime, "vault_identity": filepath.Join(keysServer, "identity.txt"),
			"bindings":    []map[string]any{{"policy_id": o.PolicyID, "source_id": source, "repository_id": repository, "native_repository_id": nc.ID, "native_config_sha256": configDigest, "source_path": o.SourceRoot, "repository_path": repo, "password": map[string]any{"id": secretID, "version": 1}}},
			"poll_millis": 500, "operation_millis": 120000, "lease_millis": 30000},
	}
	idDir := sub("agent-id")
	res.AgentConfig = map[string]any{
		"controller_url": o.Controller, "server_ca_file": filepath.Join(idDir, "server-ca.pem"), "client_ca_file": filepath.Join(idDir, "agent-ca.pem"),
		"request_directory": filepath.Join(idDir, "client-request"), "identity_file": filepath.Join(idDir, "identity.txt"), "certificate_file": filepath.Join(idDir, "certificate.pem"),
		"grant_identity_file": filepath.Join(keysAgent, "identity.txt"), "agent_id": o.AgentID, "instance": audit.Instance, "binding": binding,
		"native_repository_id": nc.ID, "native_config_sha256": configDigest, "maximum_millis": 300000, "watch_millis": 60000, "poll_millis": 2000, "manifest": true,
		"launcher": map[string]any{"launcher_path": o.Launcher, "launcher_sha256": launcherDigest, "engine_path": o.Engine, "profile_dir": profileDir,
			"protected": []string{repo, agentRuntime, o.Launcher, o.Engine}, "repository_path": repo, "runtime_dir": agentRuntime},
	}
	out, e := json.MarshalIndent(res, "", "  ")
	if e != nil {
		return res, ErrProvision
	}
	if err = os.WriteFile(sub("provision.json"), append(out, '\n'), 0o600); err != nil {
		return res, ErrProvision
	}
	return res, nil
}
