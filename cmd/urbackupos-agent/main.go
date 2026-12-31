// urbackupos-agent runs the bounded executing agent run from a protected
// local configuration. The program owns no schema migration, no service
// installer, no public endpoint and stays outside the signed update set
// until the shared component/installation contract is extended.
package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"ur-backupos/internal/agentclient"
	"ur-backupos/internal/agentrun"
	"ur-backupos/internal/agentwire"
	"ur-backupos/internal/backuptags"
	"ur-backupos/internal/buildinfo"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/strictjson"
	"ur-backupos/internal/updates"
)

type launcherConfig struct {
	LauncherPath   string   `json:"launcher_path"`
	LauncherSHA256 string   `json:"launcher_sha256"`
	EnginePath     string   `json:"engine_path"`
	ProfileDir     string   `json:"profile_dir"`
	Protected      []string `json:"protected"`
	RepositoryPath string   `json:"repository_path"`
	RuntimeDir     string   `json:"runtime_dir"`
	// Remote backs up through the controller into its repository.
	// RepositoryPath is then an empty private directory of the agent.
	Remote bool `json:"remote,omitempty"`
}

type agentConfig struct {
	// ControllerURL is the single address of the controller. ControllerURLs
	// lists up to four addresses of the same controller instead; every one is
	// checked against the same server CA.
	ControllerURL      string            `json:"controller_url,omitempty"`
	ControllerURLs     []string          `json:"controller_urls,omitempty"`
	ServerCAFile       string            `json:"server_ca_file"`
	ClientCAFile       string            `json:"client_ca_file"`
	RequestDirectory   string            `json:"request_directory"`
	IdentityFile       string            `json:"identity_file"`
	CertificateFile    string            `json:"certificate_file"`
	GrantIdentityFile  string            `json:"grant_identity_file"`
	GrantFile          string            `json:"grant_file"`
	AgentID            string            `json:"agent_id"`
	Instance           string            `json:"instance"`
	Binding            agentwire.Binding `json:"binding"`
	NativeRepositoryID string            `json:"native_repository_id"`
	NativeConfigSHA256 string            `json:"native_config_sha256"`
	MaximumMillis      int64             `json:"maximum_millis"`
	WatchMillis        int64             `json:"watch_millis"`
	PollMillis         int64             `json:"poll_millis"`
	// Manifest runs the launcher manifest mode before every data backup. It
	// stays off until the server-side completion owner expects manifests.
	Manifest bool `json:"manifest,omitempty"`
	// CertificateRenewal renews the client certificate through the server's
	// appliance intermediate (#105, stage 4). It needs client_issuer there.
	CertificateRenewal bool           `json:"certificate_renewal,omitempty"`
	Launcher           launcherConfig `json:"launcher"`
}

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	// A signal-requested stop is not a process failure or a job outcome.
	if err := run(ctx, os.Args[1:], os.Stdout); err != nil && !(errors.Is(err, context.Canceled) && ctx.Err() == context.Canceled) {
		fmt.Fprintln(os.Stderr, "agent:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, out io.Writer) error {
	if len(args) == 1 && args[0] == "--version" {
		return json.NewEncoder(out).Encode(buildinfo.Current("urbackupos-agent"))
	}
	if len(args) > 0 && args[0] == "prepare" {
		return runPrepare(args[1:], out)
	}
	if len(args) > 0 && args[0] == "install" {
		if err := runInstall(ctx, args[1:], out); !errors.Is(err, context.Canceled) {
			return err
		}
		return errors.New("interrupted; run the same command again")
	}
	if len(args) > 0 && args[0] == "pair" {
		// The command that installs the agent starts the service next, so an
		// interrupted pairing must not look like success.
		if err := runPair(ctx, args[1:], out); !errors.Is(err, context.Canceled) {
			return err
		}
		return errors.New("interrupted; run the same command again")
	}
	flags := flag.NewFlagSet("agent", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	path := flags.String("config", "", "owner-only agent configuration")
	if flags.Parse(args) != nil || flags.NArg() != 0 || !filepath.IsAbs(*path) {
		return errors.New("usage: urbackupos-agent --config <absolute-private-config.json>")
	}
	cfg, e := readAgentConfig(*path)
	if e != nil {
		return e
	}
	grantIdentity, e := readGrantIdentity(cfg.GrantIdentityFile)
	if e != nil {
		return e
	}
	client, e := agentclient.New(agentclient.Config{ControllerURL: cfg.ControllerURL, ControllerURLs: cfg.ControllerURLs, ServerCAFile: cfg.ServerCAFile, ClientCAFile: cfg.ClientCAFile, RequestDirectory: cfg.RequestDirectory, IdentityFile: cfg.IdentityFile, CertificateFile: cfg.CertificateFile, Binding: cfg.Binding})
	if e != nil {
		return errors.New("bounded agent transport unavailable")
	}
	defer client.Close()
	// Without a pre-placed lab envelope the agent asks the controller's
	// dispatch owner for the envelope of exactly the offered execution. Either
	// way agentrun opens it only against the offer and local repository pins.
	grant := func(offer agentwire.Offer) ([]byte, error) {
		return updates.ReadLocal(cfg.GrantFile, agentwire.MaxSecretPayloadBytes, true)
	}
	if cfg.GrantFile == "" {
		grant = func(offer agentwire.Offer) ([]byte, error) {
			operation, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			return client.Grant(operation, offer)
		}
	}
	launcher := agentrun.NativeLauncher{
		LauncherPath:   cfg.Launcher.LauncherPath,
		LauncherSHA256: cfg.Launcher.LauncherSHA256,
		EnginePath:     cfg.Launcher.EnginePath,
		ProfileDir:     cfg.Launcher.ProfileDir,
		Protected:      cfg.Launcher.Protected,
		RepositoryPath: cfg.Launcher.RepositoryPath,
		RuntimeDir:     cfg.Launcher.RuntimeDir,
	}
	if cfg.Launcher.Remote {
		launcher.Remote, launcher.RemoteConfigSHA256 = client.Repository, cfg.NativeConfigSHA256
	}
	runner, e := agentrun.New(agentrun.Config{
		Poll: client.Poll,
		Watch: func(ctx context.Context, offer agentwire.Offer, maximum time.Duration) (agentrun.Observation, error) {
			return client.Watch(ctx, offer, maximum)
		},
		Report:             client.Report,
		Grant:              grant,
		Launcher:           launcher,
		AgentID:            cfg.AgentID,
		Identity:           grantIdentity,
		Instance:           cfg.Instance,
		Binding:            cfg.Binding,
		NativeRepositoryID: cfg.NativeRepositoryID,
		NativeConfigSHA256: cfg.NativeConfigSHA256,
		MaximumMillis:      cfg.MaximumMillis,
		WatchMaximum:       time.Duration(cfg.WatchMillis) * time.Millisecond,
		Manifest:           cfg.Manifest,
	})
	if e != nil {
		return errors.New("agent run configuration rejected")
	}
	if cfg.CertificateRenewal {
		go renewLoop(ctx, client, os.Stderr)
	}
	return runner.Loop(ctx, time.Duration(cfg.PollMillis)*time.Millisecond)
}

// renewLoop checks every ten minutes whether the client certificate is due
// and warns while less than two hours remain. Messages carry no secrets.
func renewLoop(ctx context.Context, client *agentclient.Client, log io.Writer) {
	ticker := time.NewTicker(10 * time.Minute)
	defer ticker.Stop()
	for {
		operation, cancel := context.WithTimeout(ctx, 30*time.Second)
		state, err := client.Renew(operation, time.Now().UTC())
		cancel()
		switch {
		case err != nil:
			fmt.Fprintln(log, "agent: certificate renewal failed; retrying")
		case state != agentclient.RenewNotDue:
			fmt.Fprintln(log, "agent: certificate", state, "valid until", client.NotAfter().UTC().Format(time.RFC3339))
		}
		if left := time.Until(client.NotAfter()); left < 2*time.Hour {
			fmt.Fprintln(log, "agent: client certificate expires in", left.Round(time.Minute))
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func readAgentConfig(path string) (agentConfig, error) {
	var cfg agentConfig
	if !filepath.IsAbs(path) {
		return cfg, errors.New("invalid private agent configuration")
	}
	data, e := updates.ReadLocal(path, 16<<10, true)
	if e != nil || strictjson.Decode(data, &cfg) != nil || !validAgentConfig(cfg) {
		return agentConfig{}, errors.New("invalid private agent configuration")
	}
	return cfg, nil
}

func validAgentConfig(cfg agentConfig) bool {
	if _, e := agentclient.Controllers(cfg.ControllerURL, cfg.ControllerURLs); e != nil || !cfg.Binding.Valid() || !backuptags.ValidRandom(cfg.Instance) || !digest64(cfg.NativeRepositoryID) || !digest64(cfg.NativeConfigSHA256) {
		return false
	}
	if cfg.MaximumMillis < 1 || cfg.MaximumMillis > int64(7*24*time.Hour/time.Millisecond) || cfg.WatchMillis < 1 || cfg.WatchMillis > int64(7*24*time.Hour/time.Millisecond) || cfg.PollMillis < 1000 || cfg.PollMillis > int64(time.Hour/time.Millisecond) {
		return false
	}
	launcher := []string{cfg.Launcher.LauncherPath, cfg.Launcher.EnginePath, cfg.Launcher.ProfileDir, cfg.Launcher.RepositoryPath, cfg.Launcher.RuntimeDir, cfg.ServerCAFile, cfg.ClientCAFile, cfg.RequestDirectory, cfg.IdentityFile, cfg.CertificateFile, cfg.GrantIdentityFile}
	if cfg.GrantFile != "" {
		// Optional pre-placed lab envelope; empty means controller delivery.
		launcher = append(launcher, cfg.GrantFile)
	}
	for _, path := range launcher {
		if !privatePath(path) {
			return false
		}
	}
	if len(cfg.Launcher.Protected) < 1 || len(cfg.Launcher.Protected) > 32 {
		return false
	}
	for _, path := range cfg.Launcher.Protected {
		if !privatePath(path) {
			return false
		}
	}
	return len(cfg.Launcher.LauncherSHA256) == 64
}

func privatePath(path string) bool {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || len(path) > 4096 || strings.ContainsAny(path, "\r\n\x00") {
		return false
	}
	for _, value := range path {
		if value < 32 || value == 127 {
			return false
		}
	}
	return true
}

func digest64(value string) bool {
	data, e := hex.DecodeString(value)
	return e == nil && len(data) == 32 && hex.EncodeToString(data) == value
}

// readGrantIdentity reads the protected local age identity of the bound
// grant delivery. The value is validated by the grant open, never logged and
// never leaves this process.
func readGrantIdentity(path string) (string, error) {
	data, e := privatefs.ReadPrivate(path, 128)
	if e != nil {
		return "", errors.New("protected agent identity unavailable")
	}
	text := strings.TrimSpace(string(data))
	if text == "" || len(text) > 128 || strings.ContainsAny(text, "\r\n\x00") {
		return "", errors.New("protected agent identity rejected")
	}
	return text, nil
}
