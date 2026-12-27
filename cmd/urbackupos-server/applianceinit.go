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
	"ur-backupos/internal/configbackup"
	"ur-backupos/internal/pki"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/secrets"
	"ur-backupos/internal/server"
	"ur-backupos/internal/state"
	"ur-backupos/internal/sysupdate"
)

// Appliance first start (#33, docs/architecture/2026-12-20-appliance-first-start.md).
//
//	appliance-init --dir D --scratch S --notice N [--listen-ip IP]
//
// D is the empty private service directory, S a private directory on tmpfs
// for the moment the root key is usable, N a new file for the console notice
// (secrets: one-time console password and the root recovery key). The
// configuration file is written last; a directory with anything in it but no
// configuration is a broken earlier attempt and is refused, never cleaned up.
const (
	applianceAPIPort = 9300
	applianceWebPort = 9301
	applianceAdminID = "admin"
	applianceConfig  = "server.json"
	// applianceRecoveryRecipient holds the age public key of the recovery key.
	applianceRecoveryRecipient = "recovery-recipient.txt"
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
	ConsoleUser   string `json:"console_account"`
	RootRecipient string `json:"root_recipient"`
}

func runApplianceInit(ctx context.Context, args []string, out io.Writer) error {
	flags := flag.NewFlagSet("appliance-init", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	dir := flags.String("dir", "", "empty private service directory")
	scratch := flags.String("scratch", "", "private tmpfs directory")
	notice := flags.String("notice", "", "new console notice file")
	listen := flags.String("listen-ip", "", "listen IP (default: the one private IPv4 address)")
	if flags.Parse(args) != nil || flags.NArg() != 0 || !filepath.IsAbs(*dir) || !filepath.IsAbs(*scratch) || !filepath.IsAbs(*notice) {
		return errors.New("usage: appliance-init --dir D --scratch S --notice N [--listen-ip IP]")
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
	report, secretsText, err := applianceInit(ctx, *dir, *scratch, ip, time.Now().UTC())
	if err != nil {
		return err
	}
	f, err := os.OpenFile(*notice, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return errors.New("create console notice")
	}
	_, writeErr := f.WriteString(secretsText)
	if closeErr := f.Close(); writeErr != nil || closeErr != nil {
		return errors.New("write console notice")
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
		if _, err := os.Lstat(filepath.Join(dir, applianceConfig)); err == nil {
			return report, "", errors.New("appliance already initialized")
		}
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
	// The root key is sealed to a recovery identity that exists only here and
	// on the console notice: the appliance cannot sign a new intermediate
	// without the operator.
	work, err := os.MkdirTemp(scratch, "root-")
	if err != nil {
		return report, "", errors.New("create scratch directory")
	}
	defer os.RemoveAll(work)
	recovery := filepath.Join(work, "recovery")
	if err = secrets.InitializeIdentity(recovery); err != nil {
		return report, "", err
	}
	recoveryIdentity, err := secrets.ReadIdentity(filepath.Join(recovery, "identity.txt"))
	if err != nil {
		return report, "", err
	}
	recipient, err := secrets.ReadRecipient(filepath.Join(recovery, "recipient.txt"))
	if err != nil {
		return report, "", err
	}
	// The public half of the recovery key: the pool helper encrypts the LUKS
	// rescue bundle to it. urbackupos-setup.service copies it to a root-owned
	// place, so the server user cannot swap it later.
	if err = writeNewPrivateFile(path(applianceRecoveryRecipient), []byte(recipient+"\n")); err != nil {
		return report, "", errors.New("write recovery recipient")
	}
	if err = store.AuditedPKI(ctx, "root", "", "", "", path("root-ca"), filepath.Join(recovery, "recipient.txt")); err != nil {
		return report, "", errors.New("create root CA")
	}
	if err = pki.CreateIntermediateRequest(path("intermediate-request"), path("appliance-key/recipient.txt")); err != nil {
		return report, "", errors.New("create intermediate request")
	}
	if err = store.AuditedPKI(ctx, "intermediate", path("root-ca"), filepath.Join(recovery, "identity.txt"), path("intermediate-request/request.pem"), path("intermediate"), ""); err != nil {
		return report, "", errors.New("issue intermediate CA")
	}
	if err = os.RemoveAll(work); err != nil {
		return report, "", errors.New("remove scratch root key material")
	}
	rootPEM, err := privatefs.ReadPrivate(path("root-ca/ca.pem"), 16<<10)
	if err != nil {
		return report, "", err
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(rootPEM) {
		return report, "", errors.New("read root CA")
	}
	issuer, err := pki.LoadIntermediate(path("intermediate-request"), path("appliance-key/identity.txt"), path("intermediate/intermediate.pem"), roots, now)
	if err != nil {
		return report, "", err
	}
	// The configuration needs one bootstrap client. It is a status client of
	// this appliance; its key stays here for a local health probe.
	statusKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return report, "", errors.New("generate status key")
	}
	statusChain, err := issuer.IssueClient(statusKey.Public(), pki.MaxLeafLifetime, now)
	if err != nil {
		return report, "", err
	}
	statusCert, err := access.VerifyClientPEM(statusChain, roots, now)
	if err != nil {
		return report, "", errors.New("verify status client")
	}
	statusKeyDER, err := x509.MarshalPKCS8PrivateKey(statusKey)
	if err != nil {
		return report, "", errors.New("encode status key")
	}
	if err = privatefs.CreateBundle(path("status-client"), "appliance-status-client-v1", map[string][]byte{"client.pem": statusChain, "client-key.pem": pemBlock("PRIVATE KEY", statusKeyDER)}); err != nil {
		return report, "", err
	}
	// The server certificate comes from its own CA, apart from the client CA:
	// agents trust the CA, so a new address does not cut them off.
	if err = pki.InitializeServerCA(path(applianceServerCA), now); err != nil {
		return report, "", err
	}
	serverCAFile := filepath.Join(path(applianceServerCA), "ca.pem")
	certPEM, keyPEM, err := pki.IssueServer(path(applianceServerCA), ip, now)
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
	password, err := state.OnetimePassword()
	if err != nil {
		return report, "", err
	}
	if err = store.CreateConsoleAccount(ctx, access.Principal{ID: applianceAdminID, Role: access.Administrator}, password, now); err != nil {
		return report, "", errors.New("create console account")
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
		Clients:            []server.Client{{Fingerprint: statusCert.Fingerprint(), Role: string(access.DevelopmentStatus)}},
		StateDir:           stateDir,
		ManagedIdentities:  true,
		ConsoleAccounts:    true,
		// Pool page: plan from lsblk, create/rebuild through the root helper
		// urbackupos-pool (spool from tmpfiles.d, slots below /mnt/ubos-pool).
		StorageDiskObservation: true,
		PoolSpoolDir:           "/var/lib/urbackupos-pool",
		PoolMountRoot:          "/mnt/ubos-pool",
		// Bucket limits through the root helper urbackupos-quota.
		QuotaSpoolDir: "/var/lib/urbackupos-quota",
		// Networks for console and agents through the root helper urbackupos-firewall.
		FirewallSpoolDir: "/var/lib/urbackupos-firewall",
		// Address of the appliance through the root helper urbackupos-network.
		NetworkSpoolDir: "/var/lib/urbackupos-network",
		// Restart and power off through the root helper urbackupos-power.
		PowerSpoolDir: "/var/lib/urbackupos-power",
		// Updates through the root helper urbackupos-sysupdate.
		UpdateDir:      sysupdate.Directory,
		UpdateSpoolDir: sysupdate.Spool,
		// Configuration backup through the root helper urbackupos-config.
		ConfigDir:      configbackup.Directory,
		ConfigSpoolDir: configbackup.Spool,
		// Name, time zone and time servers through urbackupos-host.
		HostSpoolDir: "/var/lib/urbackupos-host",
		// System journal through the reader urbackupos-journal.
		JournalSocket: "/run/urbackupos-journal.sock",
		AgentPlans:    &plans,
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
	if err = writeNewPrivateFile(path(applianceConfig), append(data, '\n')); err != nil {
		return report, "", err
	}
	report = applianceInitReport{Initialized: true, ListenIP: ip.String(), WebURL: cfg.BrowserOrigin, TLSSHA256: tlsSum, ServerCA256: caSum, ConsoleUser: applianceAdminID, RootRecipient: recipient}
	return report, applianceNotice(report, password, recoveryIdentity), nil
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

func applianceNotice(r applianceInitReport, password, recovery string) string {
	return fmt.Sprintf(`
==================== Ur-BackupOS ====================
Weboberflaeche / Web console:  %s
Zertifikat SHA-256 / Certificate SHA-256:
  %s
Server-CA SHA-256 (bleibt bei neuer Adresse / stays with a new address):
  %s
Konto / Account:  %s
Einmalpasswort / One-time password:  %s
  Bei der ersten Anmeldung den zweiten Faktor (TOTP) einrichten.
  Set up the second factor (TOTP) at the first login.
Wiederherstellungsschluessel der Wurzel-CA / Root CA recovery key:
  %s
  Aufschreiben und getrennt aufbewahren; er wird nirgends gespeichert.
  Write it down and keep it apart; it is not stored anywhere.
Diese Anzeige verschwindet beim naechsten Neustart.
This notice disappears at the next restart.
=====================================================
`, r.WebURL, r.TLSSHA256, r.ServerCA256, r.ConsoleUser, password, recovery)
}
