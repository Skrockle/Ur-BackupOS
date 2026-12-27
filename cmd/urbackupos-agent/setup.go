package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"time"

	"ur-backupos/internal/agentclient"
	"ur-backupos/internal/agentsetup"
	"ur-backupos/internal/nativeexec"
	"ur-backupos/internal/pki"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/secrets"
	"ur-backupos/internal/sourceprofile"
	"ur-backupos/internal/updates"
)

const (
	defaultAgentDirectory = "/var/lib/urbackupos-agent"
	defaultProgramPath    = "/usr/libexec/urbackupos"
)

// effectiveUser is replaced by tests.
var effectiveUser = os.Geteuid

// setupPaths is the private directory of one computer. It lies on a persistent
// file system: the runtime directory carries the lock of a running backup.
type setupPaths struct{ base string }

func (p setupPaths) at(name string) string { return filepath.Join(p.base, name) }
func (p setupPaths) config() string        { return p.at("agent.json") }

// runPrepare creates the keys once and prints the request block. Repeating it
// prints the same block.
func runPrepare(args []string, out io.Writer) error {
	flags := flag.NewFlagSet("prepare", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	dir := flags.String("dir", defaultAgentDirectory, "private agent directory")
	if flags.Parse(args) != nil || flags.NArg() != 0 || !privatePath(*dir) {
		return errors.New("usage: urbackupos-agent prepare [--dir <absolute-directory>]")
	}
	if effectiveUser() == 0 {
		return errors.New("run the agent as the user who owns the files, not as root")
	}
	request, err := prepareComputer(setupPaths{*dir})
	if err != nil {
		return err
	}
	text, err := request.Encode()
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "%sFingerprint: %s\n", text, request.Fingerprint())
	return err
}

func prepareComputer(p setupPaths) (agentsetup.Request, error) {
	if err := os.Mkdir(p.base, 0o700); err != nil && !os.IsExist(err) {
		return agentsetup.Request{}, errors.New("agent directory cannot be created")
	}
	info, err := os.Lstat(p.base)
	if err != nil || !info.IsDir() || !privatefs.PrivateOwned(info) {
		return agentsetup.Request{}, errors.New("agent directory must be private and belong to the user of the agent")
	}
	for _, step := range []struct {
		name   string
		create func(string) error
	}{
		{"transport-identity", secrets.InitializeIdentity},
		{"client-request", func(path string) error {
			return pki.CreateRequest(path, p.at("transport-identity/recipient.txt"))
		}},
		{"grant-identity", secrets.InitializeIdentity},
	} {
		if _, err := os.Lstat(p.at(step.name)); os.IsNotExist(err) {
			if step.create(p.at(step.name)) != nil {
				return agentsetup.Request{}, errors.New("agent keys not created")
			}
		}
	}
	return readRequest(p)
}

// readRequest refuses an interrupted bundle instead of replacing a key.
func readRequest(p setupPaths) (agentsetup.Request, error) {
	files, err := privatefs.ReadBundle(p.at("client-request"), "client-request-v1", []string{"request.pem", "client-key.age"})
	if err != nil {
		return agentsetup.Request{}, errors.New("agent keys missing or incomplete")
	}
	recipient, err := secrets.ReadRecipient(p.at("grant-identity/recipient.txt"))
	if err != nil {
		return agentsetup.Request{}, errors.New("agent keys missing or incomplete")
	}
	request := agentsetup.Request{Format: 1, CSR: string(files["request.pem"]), Recipient: recipient}
	if request.Fingerprint() == "" {
		return agentsetup.Request{}, errors.New("agent keys missing or incomplete")
	}
	return request, nil
}

func runInstall(ctx context.Context, args []string, out io.Writer) error {
	flags := flag.NewFlagSet("install", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	dir := flags.String("dir", defaultAgentDirectory, "private agent directory")
	programs := flags.String("programs", defaultProgramPath, "directory of restic and urbackupos-source-exec")
	if flags.Parse(args) != nil || flags.NArg() != 1 || !privatePath(*dir) || !privatePath(*programs) {
		return errors.New("usage: urbackupos-agent install [--dir <absolute-directory>] [--programs <absolute-directory>] <setup-file>")
	}
	data, err := updates.ReadLocal(flags.Arg(0), agentsetup.MaxSetupBytes, false)
	if err != nil {
		return errors.New("setup file unreadable")
	}
	setup, err := agentsetup.DecodeSetup(data)
	if err != nil {
		return err
	}
	if err = installComputer(ctx, setupPaths{*dir}, *programs, nativeexec.ResticLinuxAMD64Digest, setup); err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "Connected as %s. Start the agent with: urbackupos-agent --config %s\n", setup.AgentID, setupPaths{*dir}.config())
	return err
}

// installComputer writes everything the agent needs and enrolls last but one:
// agent.json appears only after the server accepted this computer. A repeated
// call continues. A newer setup file for the same plan replaces the certificate
// and moves the computer to the installed programs if they are the server's;
// otherwise it keeps those it has.
func installComputer(ctx context.Context, p setupPaths, programs, engineDigest string, s agentsetup.Setup) error {
	request, err := readRequest(p)
	if err != nil {
		return err
	}
	if request.Fingerprint() != s.Fingerprint {
		return errors.New("setup file belongs to another computer")
	}
	cfg := computerConfig(p, engineDigest, s)
	if !validAgentConfig(cfg) {
		return agentsetup.ErrSetup
	}
	if err := os.Mkdir(p.at("tools"), 0o700); err != nil && !os.IsExist(err) {
		return errors.New("agent directory cannot be created")
	}
	current, currentErr := readAgentConfig(p.config())
	if currentErr != nil {
		if _, err := os.Lstat(p.config()); !os.IsNotExist(err) {
			return errors.New("existing agent configuration unreadable")
		}
	}
	for _, tool := range []struct{ name, path, digest string }{{"restic", cfg.Launcher.EnginePath, engineDigest}, {"urbackupos-source-exec", cfg.Launcher.LauncherPath, s.LauncherSHA256}} {
		if err := nativeexec.InstallCopy(filepath.Join(programs, tool.name), tool.path, tool.digest); err != nil {
			if currentErr != nil {
				return fmt.Errorf("%s is missing in %s or has another version than the server", tool.name, programs)
			}
			cfg.Launcher.EnginePath, cfg.Launcher.LauncherPath, cfg.Launcher.LauncherSHA256 = current.Launcher.EnginePath, current.Launcher.LauncherPath, current.Launcher.LauncherSHA256
			break
		}
	}
	want, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return agentsetup.ErrSetup
	}
	want = append(want, '\n')
	if currentErr == nil {
		// Only the server's addresses and the programs may change; the plan stays.
		current.ControllerURL, current.ControllerURLs = "", cfg.ControllerURLs
		current.Launcher.EnginePath, current.Launcher.LauncherPath, current.Launcher.LauncherSHA256 = cfg.Launcher.EnginePath, cfg.Launcher.LauncherPath, cfg.Launcher.LauncherSHA256
		if !reflect.DeepEqual(current, cfg) {
			return errors.New("this computer is already set up for another plan or server")
		}
	}
	for _, name := range []string{"repository", "runtime", "runtime/tmp"} {
		if err := os.Mkdir(p.at(name), 0o700); err != nil && !os.IsExist(err) {
			return errors.New("agent directory cannot be created")
		}
	}
	profile := sourceprofile.Profile{Format: 1, PolicyID: s.Binding.PolicyIDs[0], SourceID: s.Binding.SourceID, RepositoryID: s.Binding.RepositoryID, Root: s.SourcePath, Consistency: "live-files", ExplicitLive: true, Paths: []string{"."}}
	if _, err := os.Lstat(cfg.Launcher.ProfileDir); os.IsNotExist(err) {
		if sourceprofile.Initialize(cfg.Launcher.ProfileDir, profile, s.Binding, cfg.Launcher.Protected) != nil {
			return errors.New("source directory missing, a link, or it contains the agent directory or its programs")
		}
	}
	handle, err := sourceprofile.Open(cfg.Launcher.ProfileDir, s.Binding, cfg.Launcher.Protected)
	if err != nil {
		return errors.New("source directory changed since the first setup")
	}
	stored, err := handle.Profile()
	handle.Close()
	if err != nil || stored.Root != s.SourcePath {
		return errors.New("source directory differs from the first setup")
	}
	connect := func() (*agentclient.Client, error) {
		return agentclient.New(agentclient.Config{ControllerURLs: cfg.ControllerURLs, ServerCAFile: cfg.ServerCAFile, ClientCAFile: cfg.ClientCAFile, RequestDirectory: cfg.RequestDirectory, IdentityFile: cfg.IdentityFile, CertificateFile: cfg.CertificateFile, Binding: cfg.Binding})
	}
	if _, err := os.Lstat(p.config()); err == nil {
		// A working certificate may already be a renewed one: an old setup file
		// must not put the first certificate back.
		if client, err := connect(); err == nil {
			_, err = client.Poll(ctx)
			client.Close()
			if err == nil {
				return replacePrivate(p.config(), want)
			}
		}
	}
	for path, content := range map[string]string{cfg.ServerCAFile: s.ServerCA, cfg.ClientCAFile: s.ClientCA, cfg.CertificateFile: s.Certificate} {
		if err := replacePrivate(path, []byte(content)); err != nil {
			return err
		}
	}
	client, err := connect()
	if err != nil {
		return errors.New("certificate expired or not issued for this computer")
	}
	defer client.Close()
	if client.Enroll(ctx, s.Token, connectPatience) != nil {
		return errors.New("server not reachable or the setup file has expired")
	}
	return replacePrivate(p.config(), want)
}

// connectPatience covers the restart of the server and of its storage.
var connectPatience = 45 * time.Second

func computerConfig(p setupPaths, engineDigest string, s agentsetup.Setup) agentConfig {
	launcher, engine := p.at("tools/urbackupos-source-exec-"+s.LauncherSHA256), p.at("tools/restic-"+engineDigest)
	return agentConfig{
		ControllerURLs: s.ControllerURLs, ServerCAFile: p.at("server-ca.pem"), ClientCAFile: p.at("client-ca.pem"),
		RequestDirectory: p.at("client-request"), IdentityFile: p.at("transport-identity/identity.txt"), CertificateFile: p.at("client.pem"),
		GrantIdentityFile: p.at("grant-identity/identity.txt"), AgentID: s.AgentID, Instance: s.Instance, Binding: s.Binding,
		NativeRepositoryID: s.NativeRepositoryID, NativeConfigSHA256: s.NativeConfigSHA256,
		MaximumMillis: 86400000, WatchMillis: 86400000, PollMillis: 5000, Manifest: true, CertificateRenewal: true,
		Launcher: launcherConfig{LauncherPath: launcher, LauncherSHA256: s.LauncherSHA256, EnginePath: engine, ProfileDir: p.at("source-profile"), Protected: []string{p.base}, RepositoryPath: p.at("repository"), RuntimeDir: p.at("runtime"), Remote: true},
	}
}

// replacePrivate swaps one file atomically and never follows a link.
func replacePrivate(path string, data []byte) error {
	failed := errors.New("agent file not written")
	temporary := path + ".new"
	if err := os.Remove(temporary); err != nil && !os.IsNotExist(err) {
		return failed
	}
	f, err := os.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return failed
	}
	_, writeErr := f.Write(data)
	syncErr := f.Sync()
	if closeErr := f.Close(); writeErr != nil || syncErr != nil || closeErr != nil || os.Rename(temporary, path) != nil {
		return failed
	}
	return privatefs.SyncDirectory(filepath.Dir(path))
}
