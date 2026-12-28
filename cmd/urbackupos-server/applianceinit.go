package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/pki"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/secrets"
	"ur-backupos/internal/server"
	"ur-backupos/internal/state"
)

// Appliance first start (#33, docs/architecture/2026-12-20-appliance-first-start.md).
//
//	appliance-init --dir D --scratch S --recovery R [--listen-ip IP]
//
// D is the empty private service directory, S a private directory on tmpfs
// for the moment the root key is usable, R a private directory on tmpfs from
// which the console shows the recovery key to the first administrator. The
// configuration file is written last; a directory with anything in it but no
// configuration is a broken earlier attempt and is refused, never cleaned up.
//
// Until the administrator has confirmed to keep the recovery key, a restart
// loses it. The command then creates a new one with everything that depends on
// it. Nothing else can exist before that confirmation, neither pool nor agent.
const (
	applianceAPIPort = 9300
	applianceWebPort = 9301
	applianceConfig  = "server.json"
	// applianceDirectory is the service directory of every appliance.
	applianceDirectory = "/srv/ubos/server"
	// applianceRecoveryRecipient holds the age public key of the recovery key.
	applianceRecoveryRecipient = "recovery-recipient.txt"
	// applianceRecoveryMarker stays until the owner keeps the recovery key.
	applianceRecoveryMarker = "recovery-unconfirmed"
	applianceRecoveryKey    = "key.txt"
	applianceRenewal        = "renew"
)

// interfaceAddrs lists the candidate addresses; tests replace it.
var interfaceAddrs = server.SystemAddresses

func pickListenIP(addrs []netip.Addr) (netip.Addr, error) {
	ip, err := server.PickListenAddress(addrs)
	if err != nil {
		return ip, fmt.Errorf("%w; pass --listen-ip", err)
	}
	return ip, nil
}

type applianceInitReport struct {
	Initialized   bool   `json:"initialized"`
	ListenIP      string `json:"listen_ip"`
	WebURL        string `json:"web_url"`
	TLSSHA256     string `json:"web_certificate_sha256"`
	ServerCA256   string `json:"server_ca_sha256"`
	RootRecipient string `json:"root_recipient"`
	Renewed       bool   `json:"renewed,omitempty"`
}

func runApplianceInit(ctx context.Context, args []string, out io.Writer) error {
	flags := flag.NewFlagSet("appliance-init", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	dir := flags.String("dir", "", "empty private service directory")
	scratch := flags.String("scratch", "", "private tmpfs directory")
	recovery := flags.String("recovery", "", "private tmpfs directory for the recovery key")
	listen := flags.String("listen-ip", "", "listen IP (default: the one private IPv4 address)")
	if flags.Parse(args) != nil || flags.NArg() != 0 || !filepath.IsAbs(*dir) || !filepath.IsAbs(*scratch) || !filepath.IsAbs(*recovery) {
		return errors.New("usage: appliance-init --dir D --scratch S --recovery R [--listen-ip IP]")
	}
	keyFile, now := filepath.Join(*recovery, applianceRecoveryKey), time.Now().UTC()
	if _, err := os.Lstat(filepath.Join(*dir, applianceConfig)); err == nil {
		report, err := applianceRecoveryRenew(ctx, *dir, *scratch, keyFile, now)
		if err != nil {
			return err
		}
		return json.NewEncoder(out).Encode(report)
	}
	var ip netip.Addr
	if *listen != "" {
		parsed, err := netip.ParseAddr(*listen)
		if err != nil || !parsed.Is4() || !(parsed.IsPrivate() || parsed.IsLoopback()) {
			return errors.New("listen IP must be a private or loopback IPv4 address")
		}
		ip = parsed
	} else {
		addrs, err := interfaceAddrs()
		if err != nil {
			return errors.New("read network interfaces")
		}
		if ip, err = pickListenIP(addrs); err != nil {
			return err
		}
	}
	report, key, err := applianceInit(ctx, *dir, *scratch, ip, now)
	if err != nil {
		return err
	}
	if err = writeNewPrivateFile(keyFile, []byte(key+"\n")); err != nil {
		return errors.New("offer recovery key")
	}
	return json.NewEncoder(out).Encode(report)
}

func applianceInit(ctx context.Context, dir, scratch string, ip netip.Addr, now time.Time) (applianceInitReport, string, error) {
	var report applianceInitReport
	entries, err := os.ReadDir(dir)
	if err != nil {
		return report, "", errors.New("service directory unavailable")
	}
	if len(entries) != 0 {
		return report, "", errors.New("service directory holds an incomplete earlier setup; check and empty it by hand")
	}
	path := func(name string) string { return filepath.Join(dir, name) }
	stateDir := path("state")
	store, err := state.Initialize(ctx, stateDir)
	if err != nil {
		return report, "", errors.New("initialize state")
	}
	defer func() {
		if store != nil {
			store.Close()
		}
	}()
	if err = secrets.InitializeIdentity(path("appliance-key")); err != nil {
		return report, "", err
	}
	// The vault has its own key: replacing it must not touch the key that
	// protects the intermediate CA (docs/architecture/2026-12-27-pool-web-setup.md).
	if err = store.EnsureVault(ctx, state.LocalVaultCaller(), path("vault-key")); err != nil {
		return report, "", err
	}
	// One bundle per plan; the server takes new ones over by restarting itself
	// (docs/architecture/2026-12-27-pool-plan-takeover.md).
	plans := server.AgentPlans{Directory: path("plans"), RuntimeDirectory: path("plan-runtime"), ProgramDirectory: "/usr/libexec/urbackupos", VaultIdentity: path("vault-key/identity.txt"),
		// Storage per computer through the root helper urbackupos-pool-source.
		Setup: &server.PoolSetup{SpoolDirectory: "/var/lib/urbackupos-pool-source", Endpoint: "https://127.0.0.1:9120", CACertPath: "/srv/ubos/rustfs-ca.pem", RecoveryRecipient: path(applianceRecoveryRecipient)}}
	if err = server.InitializeAgentPlans(plans); err != nil {
		return report, "", err
	}
	root, err := createRecoveryRoot(ctx, store, dir, dir, scratch, now)
	if err != nil {
		return report, "", err
	}
	// The server certificate comes from its own CA, apart from the client CA:
	// agents trust the CA, so a new address does not cut them off.
	if err = pki.InitializeServerCA(path(applianceServerCA), now); err != nil {
		return report, "", err
	}
	serverCAFile := filepath.Join(path(applianceServerCA), "ca.pem")
	certPEM, keyPEM, err := pki.IssueServer(path(applianceServerCA), ip, server.OwnNames(), now)
	if err != nil {
		return report, "", err
	}
	tlsSum, err := pemSum(certPEM)
	if err != nil {
		return report, "", err
	}
	caSum, err := certificateSum(serverCAFile)
	if err != nil {
		return report, "", err
	}
	if err = privatefs.CreateBundle(path(applianceTLSBundle), applianceTLSKind, map[string][]byte{"server.pem": certPEM, "server-key.pem": keyPEM}); err != nil {
		return report, "", err
	}
	// The first administrator chooses name and password in the browser.
	if err = store.OpenSetup(ctx, now); err != nil {
		return report, "", errors.New("offer the first setup")
	}
	err = store.Close()
	store = nil
	if err != nil {
		return report, "", errors.New("close state")
	}
	listen := netip.AddrPortFrom(ip, applianceAPIPort).String()
	web := netip.AddrPortFrom(ip, applianceWebPort).String()
	cfg := server.Config{
		Listen:             listen,
		WebListen:          web,
		BrowserOrigin:      "https://" + web,
		AllowPrivateListen: ip.IsPrivate(),
		CertificateFile:    path("web-tls/server.pem"),
		KeyFile:            path("web-tls/server-key.pem"),
		ClientCAFile:       path("root-ca/ca.pem"),
		ServerCAFile:       serverCAFile,
		Clients:            []server.Client{root.client},
		StateDir:           stateDir,
		ManagedIdentities:  true,
		ConsoleAccounts:    true,
		// What is the same on every appliance comes from applianceSettings.
		AgentPlans: &plans,
		ClientIssuer: &server.ClientIssuer{
			RequestDir:      path("intermediate-request"),
			IdentityFile:    path("appliance-key/identity.txt"),
			CertificateFile: path("intermediate/intermediate.pem"),
		},
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return report, "", err
	}
	if err = writeNewPrivateFile(path(applianceRecoveryMarker), []byte("1\n")); err != nil {
		return report, "", err
	}
	if err = writeNewPrivateFile(path(applianceConfig), append(data, '\n')); err != nil {
		return report, "", err
	}
	report = applianceInitReport{Initialized: true, ListenIP: ip.String(), WebURL: cfg.BrowserOrigin, TLSSHA256: tlsSum, ServerCA256: caSum, RootRecipient: root.recipient}
	return report, root.key, nil
}

// recoveryRoot is everything that hangs on one recovery key.
type recoveryRoot struct {
	recipient, key string
	client         server.Client
}

// recoveryRootParts are the entries that createRecoveryRoot writes.
var recoveryRootParts = []string{applianceRecoveryRecipient, "root-ca", "intermediate-request", "intermediate", "status-client"}

// createRecoveryRoot writes the client PKI below out. The root key is sealed to
// a recovery identity that leaves this function only as text: the appliance
// cannot sign a new intermediate without its owner.
func createRecoveryRoot(ctx context.Context, store *state.Store, dir, out, scratch string, now time.Time) (recoveryRoot, error) {
	var result recoveryRoot
	path := func(name string) string { return filepath.Join(out, name) }
	applianceKey := filepath.Join(dir, "appliance-key")
	work, err := os.MkdirTemp(scratch, "root-")
	if err != nil {
		return result, errors.New("create scratch directory")
	}
	defer os.RemoveAll(work)
	recovery := filepath.Join(work, "recovery")
	if err = secrets.InitializeIdentity(recovery); err != nil {
		return result, err
	}
	key, err := secrets.ReadIdentity(filepath.Join(recovery, "identity.txt"))
	if err != nil {
		return result, err
	}
	recipient, err := secrets.ReadRecipient(filepath.Join(recovery, "recipient.txt"))
	if err != nil {
		return result, err
	}
	// The public half of the recovery key: the pool helper encrypts the LUKS
	// rescue bundle to it. urbackupos-setup.service copies it to a root-owned
	// place, so the server user cannot swap it later.
	if err = writeNewPrivateFile(path(applianceRecoveryRecipient), []byte(recipient+"\n")); err != nil {
		return result, errors.New("write recovery recipient")
	}
	if err = store.AuditedPKI(ctx, "root", "", "", "", path("root-ca"), filepath.Join(recovery, "recipient.txt")); err != nil {
		return result, errors.New("create root CA")
	}
	if err = pki.CreateIntermediateRequest(path("intermediate-request"), filepath.Join(applianceKey, "recipient.txt")); err != nil {
		return result, errors.New("create intermediate request")
	}
	if err = store.AuditedPKI(ctx, "intermediate", path("root-ca"), filepath.Join(recovery, "identity.txt"), path("intermediate-request/request.pem"), path("intermediate"), ""); err != nil {
		return result, errors.New("issue intermediate CA")
	}
	if err = os.RemoveAll(work); err != nil {
		return result, errors.New("remove scratch root key material")
	}
	rootPEM, err := privatefs.ReadPrivate(path("root-ca/ca.pem"), 16<<10)
	if err != nil {
		return result, err
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(rootPEM) {
		return result, errors.New("read root CA")
	}
	issuer, err := pki.LoadIntermediate(path("intermediate-request"), filepath.Join(applianceKey, "identity.txt"), path("intermediate/intermediate.pem"), roots, now)
	if err != nil {
		return result, err
	}
	// The configuration needs one bootstrap client. It is a status client of
	// this appliance; its key stays here for a local health probe.
	statusKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return result, errors.New("generate status key")
	}
	statusChain, err := issuer.IssueClient(statusKey.Public(), pki.MaxLeafLifetime, now)
	if err != nil {
		return result, err
	}
	statusCert, err := access.VerifyClientPEM(statusChain, roots, now)
	if err != nil {
		return result, errors.New("verify status client")
	}
	statusKeyDER, err := x509.MarshalPKCS8PrivateKey(statusKey)
	if err != nil {
		return result, errors.New("encode status key")
	}
	if err = privatefs.CreateBundle(path("status-client"), "appliance-status-client-v1", map[string][]byte{"client.pem": statusChain, "client-key.pem": pemBlock("PRIVATE KEY", statusKeyDER)}); err != nil {
		return result, err
	}
	return recoveryRoot{recipient: recipient, key: key, client: server.Client{Fingerprint: statusCert.Fingerprint(), Role: string(access.DevelopmentStatus)}}, nil
}

// applianceRecoveryRenew replaces a recovery key that a restart took away
// before its owner had written it down. The key is offered last: an attempt
// that breaks off anywhere is repeated as a whole by the next one.
func applianceRecoveryRenew(ctx context.Context, dir, scratch, keyFile string, now time.Time) (applianceInitReport, error) {
	var report applianceInitReport
	path := func(name string) string { return filepath.Join(dir, name) }
	if _, err := os.Lstat(path(applianceRecoveryMarker)); err != nil {
		return report, errors.New("appliance already initialized")
	}
	report.Initialized = true
	if _, err := os.Lstat(keyFile); err == nil {
		return report, nil // still waiting for the administrator
	}
	cfg, err := readServerConfig(path(applianceConfig))
	if err != nil {
		return report, err
	}
	if cfg.ClientCAFile != path("root-ca/ca.pem") || cfg.ClientIssuer == nil || cfg.ClientIssuer.CertificateFile != path("intermediate/intermediate.pem") || len(cfg.Clients) != 1 {
		return report, errors.New("not the configuration of an unfinished setup")
	}
	store, err := state.Open(ctx, cfg.StateDir)
	if err != nil {
		return report, errors.New("open state")
	}
	defer store.Close()
	snapshot, err := store.Snapshot(ctx)
	if err != nil || len(snapshot.Sources) != 0 || len(snapshot.Targets) != 0 {
		return report, errors.New("the appliance is already in use")
	}
	next := path(applianceRenewal)
	if err = os.RemoveAll(next); err != nil {
		return report, errors.New("clear an earlier attempt")
	}
	if err = os.Mkdir(next, 0o700); err != nil {
		return report, errors.New("create directory for the new key")
	}
	root, err := createRecoveryRoot(ctx, store, dir, next, scratch, now)
	if err != nil {
		return report, err
	}
	for _, name := range recoveryRootParts {
		if os.RemoveAll(path(name)) != nil || os.Rename(filepath.Join(next, name), path(name)) != nil {
			return report, errors.New("replace the recovery key")
		}
	}
	if err = os.Remove(next); err != nil {
		return report, errors.New("replace the recovery key")
	}
	cfg.Clients = []server.Client{root.client}
	if err = publishConfiguration(path(applianceConfig), cfg); err != nil {
		return report, err
	}
	if err = writeNewPrivateFile(keyFile, []byte(root.key+"\n")); err != nil {
		return report, errors.New("offer recovery key")
	}
	report.RootRecipient, report.Renewed = root.recipient, true
	return report, nil
}

func firstCertificate(data []byte) (*x509.Certificate, error) {
	block, _ := pem.Decode(data)
	if block == nil || block.Type != "CERTIFICATE" {
		return nil, errors.New("read certificate")
	}
	return x509.ParseCertificate(block.Bytes)
}

func pemBlock(kind string, der []byte) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: der})
}

func writeNewPrivateFile(name string, data []byte) error {
	tmp := name + ".new"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return errors.New("create configuration")
	}
	_, writeErr := f.Write(data)
	syncErr := f.Sync()
	closeErr := f.Close()
	if writeErr != nil || syncErr != nil || closeErr != nil {
		return errors.New("write configuration")
	}
	if err = os.Link(tmp, name); err != nil {
		return errors.New("publish configuration")
	}
	if err = os.Remove(tmp); err != nil {
		return errors.New("publish configuration")
	}
	return privatefs.SyncDirectory(filepath.Dir(name))
}
