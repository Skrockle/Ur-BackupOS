// Package server provides the authenticated native development server, with an
// optional managed-identity protocol and read-only backup/status APIs.
// Only an explicitly provisioned private local job profile executes work.
// Running processes and startup readiness do not prove protected data.
package server

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/acmecert"
	"ur-backupos/internal/auditnet"
	"ur-backupos/internal/buildinfo"
	"ur-backupos/internal/heldsocket"
	"ur-backupos/internal/hostmetrics"
	"ur-backupos/internal/identifiers"
	"ur-backupos/internal/monitoring"
	"ur-backupos/internal/netguard"
	"ur-backupos/internal/objectrepo"
	"ur-backupos/internal/pki"
	"ur-backupos/internal/restgateway"
	"ur-backupos/internal/restreceiver"
	"ur-backupos/internal/state"
	"ur-backupos/internal/updates"
)

type Client struct {
	Fingerprint   string   `json:"fingerprint_sha256"`
	Role          string   `json:"role"`
	ID            string   `json:"id,omitempty"`
	SourceIDs     []string `json:"source_ids,omitempty"`
	RepositoryIDs []string `json:"repository_ids,omitempty"`
}

type Config struct {
	Listen                 string               `json:"listen"`
	CertificateFile        string               `json:"certificate_file"`
	KeyFile                string               `json:"key_file"`
	ClientCAFile           string               `json:"client_ca_file"`
	ServerCAFile           string               `json:"server_ca_file,omitempty"`
	Clients                []Client             `json:"clients"`
	StateDir               string               `json:"state_dir,omitempty"`
	ManagedIdentities      bool                 `json:"managed_identities,omitempty"`
	AuditWitnessFile       string               `json:"audit_witness_file,omitempty"`
	BrowserOrigin          string               `json:"browser_origin,omitempty"`
	StorageObservationFile string               `json:"storage_observation_file,omitempty"`
	LocalJobs              *LocalJobs           `json:"local_jobs,omitempty"`
	AgentCompletion        *AgentCompletionJobs `json:"agent_completion,omitempty"`
	AgentDispatch          *AgentDispatch       `json:"agent_dispatch,omitempty"`
	AgentPlans             *AgentPlans          `json:"agent_plans,omitempty"`
	HostMetrics            *HostMetricsSource   `json:"host_metrics,omitempty"`
	// LocalMetrics reads the system performance from the kernel instead.
	LocalMetrics bool `json:"local_metrics,omitempty"`
	// AllowPrivateListen additionally permits one explicit private-network
	// (RFC 1918/ULA) listen IP. Default stays loopback only. Client
	// certificates remain mandatory; wildcard and public addresses stay refused.
	AllowPrivateListen bool `json:"allow_private_listen,omitempty"`
	// WebListen gives the browser console its own listener (#105, stage 1 of
	// docs/architecture/2026-12-06-certificates-and-login.md). It uses server
	// TLS only, without client certificates; the console routes then leave the
	// mTLS listener, which keeps serving agents and the API. BrowserOrigin must
	// name this address. Same address rules as Listen, another port.
	WebListen string `json:"web_listen,omitempty"`
	// ConsoleAccounts turns on console accounts (password plus TOTP) on the
	// web listener (#105, stage 2). It needs WebListen, managed identities and
	// excludes the lab password login.
	ConsoleAccounts bool `json:"console_accounts,omitempty"`
	// ClientIssuer loads the appliance intermediate CA of the two-tier client
	// PKI (#105, stage 3). It must chain to ClientCAFile; the offline root key
	// never comes here. Without it the server issues no client certificates.
	ClientIssuer *ClientIssuer `json:"client_issuer,omitempty"`
	// WebACME obtains the web listener's certificate over ACME DNS-01 (#105,
	// stage 5). BrowserOrigin is then https://<domain>:<web port>. Until the
	// first certificate exists, the web listener uses CertificateFile.
	WebACME *acmecert.Config `json:"web_acme,omitempty"`
	// TestPasswordLogin enables the TEST-ONLY console password login; see its type.
	TestPasswordLogin *TestPasswordLogin `json:"test_password_login,omitempty"`
	// RecoveryKeyFile and RecoveryKeyMarker belong to the first start of an
	// appliance: the key for its owner, only in memory, and the file that stays
	// until the owner has confirmed to keep it. Nothing else opens before.
	RecoveryKeyFile   string `json:"recovery_key_file,omitempty"`
	RecoveryKeyMarker string `json:"recovery_key_marker,omitempty"`
	// StorageDiskObservation lets the console read the block device tree
	// (read-only lsblk) to plan a storage pool. It never writes to disks.
	StorageDiskObservation bool `json:"storage_disk_observation,omitempty"`
	// FirewallSpoolDir enables the firewall setup page. It is a private
	// directory (mode 0700, owned by the server user) shared with the root
	// helper urbackupos-firewall; the server only writes requests and reads
	// the status there.
	FirewallSpoolDir string `json:"firewall_spool_dir,omitempty"`
	// PoolSpoolDir and PoolMountRoot enable "rebuild the pool" on the pool
	// page: a private spool directory shared with the root helper
	// urbackupos-pool, and the directory below which the slots are mounted.
	PoolSpoolDir  string `json:"pool_spool_dir,omitempty"`
	PoolMountRoot string `json:"pool_mount_root,omitempty"`
	// QuotaSpoolDir enables the bucket limit on S3 targets: a private spool
	// directory shared with the root helper urbackupos-quota, which alone
	// holds the engine key that may change a bucket quota.
	QuotaSpoolDir string `json:"quota_spool_dir,omitempty"`
	// NetworkSpoolDir enables the network page: the private 0700 directory
	// shared with the root helper urbackupos-network. The server then also
	// ends when its address moves, so its next start takes the new one along.
	NetworkSpoolDir string `json:"network_spool_dir,omitempty"`
	// PowerSpoolDir enables restart and power off: the private 0700 directory
	// shared with the root helper urbackupos-power.
	PowerSpoolDir string `json:"power_spool_dir,omitempty"`
	// UpdateDir and UpdateSpoolDir enable updates of the appliance: private
	// 0700 directories shared with the root helper urbackupos-sysupdate, for the
	// package with the last answer and for the requests. They need PowerSpoolDir.
	UpdateDir      string `json:"update_dir,omitempty"`
	UpdateSpoolDir string `json:"update_spool_dir,omitempty"`
	// UpdateSourceDir enables the search for new versions: a private directory
	// of the server, created on demand. It needs UpdateDir.
	UpdateSourceDir string `json:"update_source_dir,omitempty"`
	// ConfigDir and ConfigSpoolDir enable the configuration backup: private
	// 0700 directories shared with the root helper urbackupos-config, for the
	// file with the last answer and for the requests.
	ConfigDir      string `json:"config_dir,omitempty"`
	ConfigSpoolDir string `json:"config_spool_dir,omitempty"`
	// ConfigKeyDir enables putting a backup back: a private directory in memory
	// that takes the recovery key to the helper. It needs ConfigDir.
	ConfigKeyDir string `json:"config_key_dir,omitempty"`
	// NotifyDir enables notifications by mail and webhook: a private directory
	// of the server, created on demand. It needs AgentPlans, whose vault key
	// seals the credentials.
	NotifyDir string `json:"notify_dir,omitempty"`
	// SessionDir keeps after which time the console signs out by itself: a
	// private directory of this service. Needs ConsoleAccounts.
	SessionDir string `json:"session_dir,omitempty"`
	// HostSpoolDir enables name, time zone and time servers: the private 0700
	// directory shared with the root helper urbackupos-host.
	HostSpoolDir string `json:"host_spool_dir,omitempty"`
	// DiskHealthFile is the status of the root helper urbackupos-disks: what the
	// disks report about themselves (SMART). The server only reads it.
	DiskHealthFile string `json:"disk_health_file,omitempty"`
	// BucketUsageFile is what the root helper urbackupos-quota measured: size
	// and limit per bucket. The server only reads it.
	BucketUsageFile string `json:"bucket_usage_file,omitempty"`
	// JournalSocket enables the system journal page: the socket of the reader
	// urbackupos-journal, which alone may read the journal.
	JournalSocket string `json:"journal_socket,omitempty"`
}

type Server struct {
	sockets       *heldsocket.Sockets
	followAddress bool
	web           *http.Server
	receiver      *restreceiver.Receiver
	repositories  *restgateway.Gateway
	objects       []*objectrepo.Repository
	http          *http.Server
	state         *state.Store
	witness       *auditnet.Client
	recoveryAdmin bool
	jobs          *localJobService
	completion    *agentCompletionService
	dispatch      *agentDispatchService
	plans         *agentPlanOwner
	browser       *browserUI
	jobMetrics    *monitoring.Store
	issuer        *pki.Intermediate
	acme          *acmecert.Manager
}

// webOrigin is the browser origin the web listener serves: its address, or
// with ACME the certificate's domain on the same port.
func webOrigin(cfg Config, web netip.AddrPort) string {
	if cfg.WebACME == nil {
		return "https://" + cfg.WebListen
	}
	if web.Port() == 443 {
		return "https://" + cfg.WebACME.Domain
	}
	return "https://" + cfg.WebACME.Domain + ":" + strconv.Itoa(int(web.Port()))
}

// ClientIssuer names the appliance intermediate: the request bundle holding
// its sealed key, the service's age identity and the issued certificate.
type ClientIssuer struct {
	RequestDir      string `json:"request_dir"`
	IdentityFile    string `json:"identity_file"`
	CertificateFile string `json:"certificate_file"`
}

// New validates all trust inputs before opening any socket. The initial
// development server deliberately accepts only explicit loopback IP addresses.
func New(cfg Config) (*Server, error) { return newServer(cfg, nil, nil) }

// NewWithReceiver transfers an already qualified internal receiver on success.
// It adds no arbitrary socket URL or new unauthenticated configuration surface.
func NewWithReceiver(cfg Config, receiver *restreceiver.Receiver, bindings []restgateway.Binding) (*Server, error) {
	if receiver == nil || !receiver.Available() {
		return nil, errors.New("qualified receiver required")
	}
	return newServer(cfg, receiver, bindings)
}

func newServer(cfg Config, receiver *restreceiver.Receiver, bindings []restgateway.Binding) (result *Server, err error) {
	// The completion owner commits only with the launcher manifest evidence of
	// VerifyCompletion (exact manifest match, one data point, one manifest
	// point). An unbounded or unmanaged profile is still refused before state
	// is opened or taken over.
	if cfg.AgentCompletion != nil && (!cfg.ManagedIdentities || !validAgentCompletionLimits(*cfg.AgentCompletion)) {
		return nil, errors.New("agent completion requires active managed state and bounded profile")
	}
	if err := validateAgentDispatchProfile(cfg); err != nil {
		return nil, err
	}
	if err := validateAgentPlans(cfg); err != nil || cfg.AgentPlans != nil && receiver != nil {
		return nil, errors.Join(errors.New("agent plans configuration rejected"), err)
	}
	addr, err := netip.ParseAddrPort(cfg.Listen)
	if err != nil || !(addr.Addr().IsLoopback() || (cfg.AllowPrivateListen && addr.Addr().IsPrivate())) || len(cfg.Clients) == 0 || len(cfg.Clients) > 32 {
		return nil, errors.New("invalid development server configuration")
	}
	var webAddr netip.AddrPort
	if cfg.WebListen != "" {
		webAddr, err = netip.ParseAddrPort(cfg.WebListen)
		if err != nil || !(webAddr.Addr().IsLoopback() || (cfg.AllowPrivateListen && webAddr.Addr().IsPrivate())) || webAddr.Port() == 0 || webAddr == addr || cfg.BrowserOrigin != webOrigin(cfg, webAddr) || (cfg.TestPasswordLogin == nil) == !cfg.ConsoleAccounts {
			// The separate console needs exactly one certificate-less login:
			// console accounts, or the lab password login.
			return nil, errors.New("invalid web listener configuration")
		}
	}
	var acmeManager *acmecert.Manager
	if a := cfg.WebACME; a != nil {
		if cfg.WebListen == "" || a.Validate() != nil {
			return nil, errors.New("invalid web ACME configuration")
		}
		provider, err := acmecert.NewCloudflare(a.DNS)
		if err != nil {
			return nil, err
		}
		if acmeManager, err = acmecert.New(*a, provider); err != nil {
			return nil, err
		}
	}
	if cfg.ConsoleAccounts && (cfg.WebListen == "" || !cfg.ManagedIdentities) {
		return nil, errors.New("console accounts require the web listener and managed identities")
	}
	principals, err := cfg.BootstrapBindings()
	if err != nil {
		return nil, err
	}
	var testGate *passwordGate
	var testCaller state.VaultCaller
	if t := cfg.TestPasswordLogin; t != nil {
		p := principals[t.ClientFingerprint]
		if cfg.BrowserOrigin == "" || len(t.Username) == 0 || len(t.Username) > 64 || len(t.Password) < 4 || len(t.Password) > 128 || p.Role != access.Administrator {
			return nil, errors.New("invalid test password login configuration")
		}
		testGate = newPasswordGate(t)
		testCaller = state.VaultCaller{Principal: p, Fingerprint: t.ClientFingerprint, Bootstrap: true}
	}
	read := func(path string, private bool) ([]byte, error) {
		if !filepath.IsAbs(path) {
			return nil, errors.New("server trust path must be absolute")
		}
		data, err := updates.ReadLocal(path, 64<<10, private)
		if err != nil {
			return nil, errors.New("invalid server trust file")
		}
		return data, nil
	}
	certPEM, err := read(cfg.CertificateFile, false)
	if err != nil {
		return nil, err
	}
	keyPEM, err := read(cfg.KeyFile, true)
	if err != nil {
		return nil, err
	}
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return nil, errors.New("invalid server TLS key pair")
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil || time.Now().Before(leaf.NotBefore) || !time.Now().Before(leaf.NotAfter) || leaf.VerifyHostname(addr.Addr().String()) != nil || (cfg.WebListen != "" && leaf.VerifyHostname(webAddr.Addr().String()) != nil) {
		return nil, errors.New("server certificate must be current and cover the listen IP")
	}
	caPEM, err := read(cfg.ClientCAFile, false)
	if err != nil {
		return nil, err
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(caPEM) {
		return nil, errors.New("invalid server client CA")
	}
	var issuer *pki.Intermediate
	if c := cfg.ClientIssuer; c != nil {
		if !filepath.IsAbs(c.RequestDir) || !filepath.IsAbs(c.IdentityFile) || !filepath.IsAbs(c.CertificateFile) || !cfg.ManagedIdentities {
			return nil, errors.New("invalid client issuer configuration")
		}
		if issuer, err = loadIssuer(*c, roots, time.Now().UTC()); err != nil {
			return nil, errors.New("client issuer rejected")
		}
	}
	var persistent *state.Store
	if cfg.StateDir != "" {
		persistent, err = state.Open(context.Background(), cfg.StateDir)
		if err != nil {
			return nil, errors.New("configured persistent state unavailable")
		}
	}
	defer func() {
		if err != nil && persistent != nil {
			err = errors.Join(err, persistent.Close())
		}
	}()
	if cfg.ManagedIdentities {
		if persistent == nil {
			return nil, errors.New("managed identities require explicit persistent state")
		}
		if err = persistent.CheckBootstrapBindings(context.Background(), principals); err != nil {
			return nil, err
		}
	}
	var updates *updateHandoff
	if cfg.UpdateDir != "" || cfg.UpdateSpoolDir != "" {
		if persistent == nil || cfg.PowerSpoolDir == "" {
			return nil, errors.New("updates require persistent state and the power helper")
		}
		if updates, err = newUpdateHandoff(cfg.UpdateDir, cfg.UpdateSpoolDir); err != nil {
			return nil, err
		}
	}
	var witnessClient *auditnet.Client
	if cfg.AuditWitnessFile != "" {
		if persistent == nil {
			return nil, errors.New("audit witness requires persistent state")
		}
		witnessClient, err = auditnet.LoadClient(cfg.AuditWitnessFile)
		if err != nil {
			return nil, err
		}
	}
	if persistent != nil {
		info, e := persistent.AuditStatus(context.Background())
		if e != nil || (info.WitnessRequired && witnessClient == nil) {
			return nil, errors.New("bound independent audit witness configuration required")
		}
	}
	recoveryAdmin := false
	recoveryFingerprint := ""
	if persistent != nil {
		pending, checkErr := persistent.VaultRecoveryPending(context.Background())
		if checkErr != nil {
			return nil, errors.New("recovered state requires independent security reconciliation")
		}
		if pending {
			if witnessClient == nil || persistent.CheckRecoveryAdministration(context.Background(), witnessClient) != nil {
				return nil, errors.New("recovered state requires fresh independent administration grant")
			}
			info, checkErr := persistent.AuditStatus(context.Background())
			if checkErr != nil || info.Grant == nil || len(cfg.Clients) != 1 || cfg.Clients[0].Fingerprint != info.Grant.Admin || cfg.Clients[0].Role != "administrator" {
				return nil, errors.New("recovery requires the single newly authorized administrator")
			}
			recoveryAdmin = true
			recoveryFingerprint = info.Grant.Admin
		}
	}
	// On trial nothing is published: after a return the witness would be ahead.
	if witnessClient != nil && !recoveryAdmin && !updates.trial() {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		complete := false
		for n := 0; n < 8; n++ {
			if persistent.PublishAudit(ctx, witnessClient) != nil {
				return nil, errors.New("independent audit startup reconciliation failed")
			}
			info, e := persistent.AuditStatus(ctx)
			if e != nil {
				return nil, e
			}
			if info.VaultArchived >= info.VaultLocal && info.IdentityArchived >= info.IdentityLocal {
				complete = true
				break
			}
		}
		if !complete {
			return nil, errors.New("independent audit startup remains incomplete")
		}
	}
	// After a configuration was put back nothing comes in from a computer until
	// an administrator has looked at the list.
	var restored *restoredGate
	if persistent != nil {
		restored = openRestoredGate(cfg, persistent)
	}
	verifyPeer := func(peer *tls.ConnectionState) (string, error) {
		if peer == nil || len(peer.VerifiedChains) == 0 || len(peer.PeerCertificates) == 0 || len(peer.PeerCertificates) > 8 {
			return "", errors.New("verified client certificate required")
		}
		leaf := peer.PeerCertificates[0]
		intermediates := x509.NewCertPool()
		for _, cert := range peer.PeerCertificates[1:] {
			intermediates.AddCert(cert)
		}
		if _, err := leaf.Verify(x509.VerifyOptions{Roots: roots, Intermediates: intermediates, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
			return "", errors.New("client certificate no longer valid")
		}
		sum := sha256.Sum256(leaf.Raw)
		return hex.EncodeToString(sum[:]), nil
	}
	authorize := func(ctx context.Context, peer *tls.ConnectionState) (access.Principal, error) {
		fp, err := verifyPeer(peer)
		if err != nil {
			return access.Principal{}, err
		}
		if principal := principals[fp]; principal.ID != "" {
			return principal, nil
		}
		if cfg.ManagedIdentities {
			return persistent.AuthenticateIdentity(ctx, fp, time.Now())
		}
		return access.Principal{}, errors.New("client identity not allowed")
	}
	var repositories *restgateway.Gateway
	if receiver != nil {
		if !cfg.ManagedIdentities || persistent == nil || recoveryAdmin {
			return nil, errors.New("repository transport requires active managed state")
		}
		repositories, err = newRepositoryGateway(cfg, persistent, witnessClient, receiver, bindings)
		if err != nil {
			return nil, err
		}
		defer func() {
			if err != nil {
				repositories.Close()
			}
		}()
	}
	metricState := monitoring.NewStore()
	metrics, err := monitoring.NewHandler(metricState)
	if err != nil {
		return nil, err
	}
	var browser *browserUI
	if cfg.BrowserOrigin != "" {
		if (cfg.WebListen == "" && cfg.BrowserOrigin != "https://"+cfg.Listen) || persistent == nil || addr.Port() == 0 || (cfg.WebListen != "" && recoveryAdmin) {
			return nil, errors.New("browser requires explicit listen origin and persistent state")
		}
		browser, err = newBrowserUI(cfg.BrowserOrigin, persistent, recoveryAdmin, cfg.ManagedIdentities)
		if err != nil {
			return nil, err
		}
		browser.certificates = newCertificateOwner(cfg, acmeManager, roots)
		browser.roots, browser.bindings, browser.agentEndpoint = roots, principals, cfg.AgentEndpoint
		if cfg.StorageDiskObservation {
			browser.diskObserver = lsblkRunner{}
			if cfg.PoolMountRoot != "" {
				browser.poolHealth = newPoolHealthWatch(lsblkRunner{}, poolSlotList, cfg.PoolMountRoot)
			}
		}
		if cfg.TestPasswordLogin != nil {
			browser.sessions.EnableLabPassword(cfg.TestPasswordLogin.ClientFingerprint)
		}
		if cfg.ConsoleAccounts {
			browser.sessions.EnableAccounts()
			if web, err := netip.ParseAddrPort(cfg.WebListen); err == nil && cfg.HostSpoolDir != "" && cfg.BrowserOrigin == "https://"+cfg.WebListen {
				browser.sessions.EnableAlias(func(host string) bool { return ownName(host, web.Port()) })
			}
			browser.accounts = true
			if !recoveryAdmin {
				if cfg.SessionDir != "" {
					if browser.limit, err = newSessionLimit(cfg.SessionDir); err != nil {
						return nil, err
					}
				}
				browser.sessions.SetAccountIdle(time.Duration(browser.limit.minutes()) * time.Minute)
			}
			if browser.recoveryKey, err = newRecoveryKeyOffer(cfg.RecoveryKeyFile, cfg.RecoveryKeyMarker); err != nil {
				return nil, err
			}
		}
		browser.storageObservationFile = cfg.StorageObservationFile
		if cfg.DiskHealthFile != "" && !filepath.IsAbs(cfg.DiskHealthFile) {
			return nil, errors.New("disk health file must be an absolute path")
		}
		if cfg.BucketUsageFile != "" && !filepath.IsAbs(cfg.BucketUsageFile) {
			return nil, errors.New("bucket usage file must be absolute")
		}
		browser.diskHealthFile, browser.bucketUsageFile = cfg.DiskHealthFile, cfg.BucketUsageFile
		if cfg.PoolSpoolDir != "" {
			if browser.poolSpool, err = newPoolHandoff(cfg.PoolSpoolDir, cfg.PoolMountRoot); err != nil {
				return nil, err
			}
		}
		if cfg.QuotaSpoolDir != "" {
			if browser.quota, err = newQuotaHandoff(cfg.QuotaSpoolDir); err != nil {
				return nil, err
			}
		}
		if cfg.LocalJobs != nil && cfg.LocalJobs.S3 != nil {
			browser.targetBuckets = map[string][]string{}
			for _, binding := range cfg.LocalJobs.S3.Bindings {
				if !contains(browser.targetBuckets[binding.RepositoryID], binding.Bucket) {
					browser.targetBuckets[binding.RepositoryID] = append(browser.targetBuckets[binding.RepositoryID], binding.Bucket)
				}
			}
		}
		if cfg.FirewallSpoolDir != "" {
			if browser.firewall, err = newFirewallHandoff(cfg.FirewallSpoolDir); err != nil {
				return nil, err
			}
		}
		if cfg.NetworkSpoolDir != "" {
			if browser.network, err = newNetworkHandoff(cfg.NetworkSpoolDir, addr.Addr(), cfg.ServerCAFile); err != nil {
				return nil, err
			}
		}
		if cfg.HostSpoolDir != "" {
			if browser.hostSetup, err = newHostHandoff(cfg.HostSpoolDir); err != nil {
				return nil, err
			}
		}
		if cfg.JournalSocket != "" {
			if browser.journal, err = newJournalReader(cfg.JournalSocket); err != nil {
				return nil, err
			}
		}
		if cfg.PowerSpoolDir != "" {
			if browser.power, err = newPowerHandoff(cfg.PowerSpoolDir, persistent); err != nil {
				return nil, err
			}
			browser.updates, browser.power.updates = updates, updates
			browser.services = readServices
		}
		if cfg.ConfigDir != "" || cfg.ConfigSpoolDir != "" {
			if browser.config, err = newConfigHandoff(cfg.ConfigDir, cfg.ConfigSpoolDir, persistent, cfg.AgentPlans, browser.poolSpool); err != nil {
				return nil, err
			}
			if cfg.ConfigKeyDir != "" && cfg.AuditWitnessFile == "" {
				info, e := os.Lstat(cfg.ConfigKeyDir)
				if e != nil || !filepath.IsAbs(cfg.ConfigKeyDir) || !info.IsDir() || info.Mode().Perm()&0o077 != 0 {
					return nil, errors.New("invalid directory for the recovery key")
				}
				browser.config.keyDir = cfg.ConfigKeyDir
			}
		}
		browser.restored = restored
		if cfg.UpdateSourceDir != "" {
			if updates == nil {
				return nil, errors.New("the update search needs updates")
			}
			if browser.search, err = newUpdateSearch(cfg.UpdateSourceDir, updates); err != nil {
				return nil, err
			}
			browser.search.hand, browser.search.idle = browser.searchHand, browser.searchIdle
			browser.search.have = func() int64 { return packageHere(updates.look(time.Now().UTC())) }
			browser.search.next = browser.nextBuild
			browser.search.misfit = func() int64 { return packageMisfit(updates.look(time.Now().UTC())) }
		}
		if cfg.NotifyDir != "" {
			if cfg.AgentPlans == nil {
				return nil, errors.New("notifications need the vault key")
			}
			if browser.notify, err = newNotifier(cfg.NotifyDir, cfg.AgentPlans.VaultIdentity, browser); err != nil {
				return nil, err
			}
			browser.notify.certificates = browser.certificates.list
		}
		if browser.config != nil {
			browser.config.notify = browser.notify
		}
		if cfg.HostMetrics != nil {
			sampler, samplerErr := newHostMetricsSampler(cfg.HostMetrics)
			if samplerErr != nil {
				return nil, samplerErr
			}
			browser.hostMetrics.Store(sampler)
		} else if cfg.LocalMetrics {
			browser.hostMetrics.Store(hostmetrics.NewLocalSampler(hostmetrics.Local{Proc: "/proc", Root: func() (uint64, uint64, error) {
				u, err := mountUse("/")
				return u.used, u.size, err
			}}, time.Now))
		}
	} else if cfg.HostMetrics != nil {
		return nil, errors.New("host metrics require the browser console")
	}
	var jobService *localJobService
	inflight := make(chan struct{}, 8)
	// dispatch is assigned below once the profile qualified; the handler reads
	// it only for the grant route, which stays unavailable while it is nil.
	var dispatch *agentDispatchService
	var plans *agentPlanOwner
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		release := sync.OnceFunc(func() { <-inflight })
		select {
		case inflight <- struct{}{}:
			defer release()
		default:
			http.Error(w, "server busy", http.StatusServiceUnavailable)
			return
		}
		if r.Method != http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/") && updates.trial() {
			// A renewed certificate or a report would be lost with a return.
			w.Header().Set("Retry-After", "60")
			http.Error(w, "a new version is on trial", http.StatusServiceUnavailable)
			return
		}
		if recoveryAdmin {
			fp, peerErr := verifyPeer(r.TLS)
			if peerErr != nil || fp != recoveryFingerprint || (r.Method != http.MethodGet && !(browser != nil && r.Method == http.MethodPost && (r.URL.Path == "/admin/login" || r.URL.Path == "/admin/logout"))) {
				http.Error(w, "recovery administration is read-only", http.StatusForbidden)
				return
			}
			if persistent.CheckRecoveryAdministration(r.Context(), witnessClient) != nil {
				http.Error(w, "fresh recovery confirmation unavailable", http.StatusServiceUnavailable)
				return
			}
		}
		wait := func() {
			w.Header().Set("Retry-After", "60")
			http.Error(w, "computers wait for their release", http.StatusServiceUnavailable)
		}
		if cfg.ManagedIdentities && r.URL.Path == "/api/v1/identities/enroll" {
			if restored.closed() {
				wait()
				return
			}
			fp, err := verifyPeer(r.TLS)
			if err != nil {
				http.Error(w, "client authentication required", http.StatusUnauthorized)
				return
			}
			if principals[fp].ID != "" {
				http.Error(w, "access denied", http.StatusForbidden)
				return
			}
			serveEnrollment(w, r, persistent, roots)
			return
		}
		if cfg.WebListen != "" && (r.URL.Path == "/" || strings.HasPrefix(r.URL.Path, "/admin/")) {
			// The console lives on its own listener.
			http.Error(w, "route not found", http.StatusNotFound)
			return
		}
		if testGate != nil && cfg.WebListen == "" && (r.TLS == nil || len(r.TLS.PeerCertificates) == 0) {
			// Certificate-less lab access reaches only the console.
			if browser != nil && (r.URL.Path == "/" || strings.HasPrefix(r.URL.Path, "/admin/")) {
				browser.serveMode(w, r, testCaller, testGate)
				return
			}
			http.Error(w, "client authentication required", http.StatusUnauthorized)
			return
		}
		principal, err := authorize(r.Context(), r.TLS)
		if err != nil {
			http.Error(w, "client authentication required", http.StatusUnauthorized)
			return
		}
		if fp, _ := verifyPeer(r.TLS); restored.closed() && principals[fp].ID == "" {
			wait()
			return
		}
		if browser != nil && (r.URL.Path == "/" || strings.HasPrefix(r.URL.Path, "/admin/")) {
			fp, _ := verifyPeer(r.TLS)
			browser.serve(w, r, state.VaultCaller{Principal: principal, Fingerprint: fp, Bootstrap: principals[fp].ID != ""})
			return
		}
		if r.URL.Path == "/api/v1/catalogs" || r.URL.Path == "/api/v1/catalogs/status" || r.URL.Path == "/api/v1/catalogs/directory" {
			fp, _ := verifyPeer(r.TLS)
			serveCatalogCommand(w, r, persistent, jobService, state.VaultCaller{Principal: principal, Fingerprint: fp, Bootstrap: principals[fp].ID != ""})
			return
		}
		if r.URL.Path == "/api/v1/restores" || r.URL.Path == "/api/v1/restores/preview" {
			fp, _ := verifyPeer(r.TLS)
			serveRestoreCommand(w, r, persistent, jobService, state.VaultCaller{Principal: principal, Fingerprint: fp, Bootstrap: principals[fp].ID != ""})
			return
		}
		if cfg.ManagedIdentities && r.URL.Path == "/api/v1/identities/revoke" {
			if !principal.Allows(access.ManageIdentities, access.Scope{}) {
				http.Error(w, "access denied", http.StatusForbidden)
				return
			}
			fp, _ := verifyPeer(r.TLS)
			serveRevocation(w, r, persistent, principal, fp, principals[fp].ID != "")
			return
		}
		if issuer != nil && r.URL.Path == "/api/v1/agent/renew" {
			if principal.Role != access.Agent {
				http.Error(w, "access denied", http.StatusForbidden)
				return
			}
			serveRenewal(w, r, persistent, roots, issuer, principals)
			return
		}
		if cfg.ManagedIdentities && r.URL.Path == "/api/v1/identities/rotate" {
			if principal.Role != access.Agent {
				http.Error(w, "access denied", http.StatusForbidden)
				return
			}
			serveRotation(w, r, persistent, roots, principals)
			return
		}
		if cfg.ManagedIdentities && (r.URL.Path == "/api/v1/agent/offers" || r.URL.Path == "/api/v1/agent/status" || r.URL.Path == "/api/v1/agent/grant") {
			if principal.Role != access.Agent {
				http.Error(w, "access denied", http.StatusForbidden)
				return
			}
			fp, e := verifyPeer(r.TLS)
			if e != nil {
				http.Error(w, "client authentication required", http.StatusUnauthorized)
				return
			}
			if r.URL.Path == "/api/v1/agent/offers" {
				dispatch.present(principal.ID)
				dispatch.reported(principal.ID, r.UserAgent())
				serveAgentOffers(w, r, persistent, fp)
			} else if r.URL.Path == "/api/v1/agent/grant" {
				serveAgentGrant(w, r, persistent, dispatch, principal.ID, fp)
			} else {
				serveAgentStatus(w, r, persistent, fp)
			}
			return
		}
		if strings.HasPrefix(r.URL.Path, restgateway.Prefix) {
			if repositories == nil {
				http.Error(w, "route not found", http.StatusNotFound)
				return
			}
			if plans != nil && plans.status().Phase == PlansStopped {
				http.Error(w, "jobs are stopped", http.StatusServiceUnavailable)
				return
			}
			if receiver != nil && !receiver.Available() {
				http.Error(w, "native receiver unavailable", http.StatusServiceUnavailable)
				return
			}
			// Object transfers run on the gateway's own budget. Holding a common
			// slot here would let one backup starve the heartbeats of all.
			release()
			fp, _ := verifyPeer(r.TLS)
			serveRepository(w, r, persistent, repositories, principal, fp, principals[fp].ID != "")
			return
		}
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if r.URL.RawQuery != "" || r.URL.ForceQuery || r.ContentLength != 0 || len(r.TransferEncoding) != 0 {
			http.Error(w, "parameters and bodies not allowed", http.StatusBadRequest)
			return
		}
		if principal.Allows(access.ReadMetrics, access.Scope{}) != (r.URL.Path == "/metrics") {
			http.Error(w, "access denied", http.StatusForbidden)
			return
		}
		if principal.Allows(access.ReadMetrics, access.Scope{}) {
			metrics.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1/vault" || r.URL.Path == "/api/v1/vault/audit" {
			fp, _ := verifyPeer(r.TLS)
			serveVaultMetadata(w, r, persistent, state.VaultCaller{Principal: principal, Fingerprint: fp, Bootstrap: principals[fp].ID != ""})
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/v1/jobs/") {
			serveJob(w, r, persistent, principal)
			return
		}
		if cfg.ManagedIdentities && r.URL.Path == "/api/v1/identity" {
			if principal.Role != access.DevelopmentStatus {
				_ = json.NewEncoder(w).Encode(struct {
					ID   string      `json:"id"`
					Role access.Role `json:"role"`
				}{principal.ID, principal.Role})
				return
			}
			http.Error(w, "access denied", http.StatusForbidden)
			return
		}
		if !principal.Allows(access.ReadStatus, access.Scope{}) {
			http.Error(w, "access denied", http.StatusForbidden)
			return
		}
		switch r.URL.Path {
		case "/healthz":
			_ = json.NewEncoder(w).Encode(struct {
				Alive bool `json:"alive"`
			}{true})
		case "/readyz":
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(struct {
				BackupReady bool `json:"backup_ready"`
			}{false})
		case "/api/v1/status":
			var counts *stateCounts
			var progress *auditProgress
			if witnessClient != nil {
				info, err := persistent.AuditStatus(r.Context())
				if err != nil {
					http.Error(w, "audit progress unavailable", http.StatusServiceUnavailable)
					return
				}
				progress = &auditProgress{Epoch: info.Epoch, VaultArchived: info.VaultArchived, IdentityArchived: info.IdentityArchived, VaultLocal: info.VaultLocal, IdentityLocal: info.IdentityLocal, Pending: info.PublicationPending, QuotaAlarm: info.QuotaAlarm}
			}
			if persistent != nil {
				snapshot, err := persistent.Snapshot(r.Context())
				if err != nil {
					http.Error(w, "persistent state unavailable", http.StatusServiceUnavailable)
					return
				}
				counts = &stateCounts{Sources: len(snapshot.Sources), Targets: len(snapshot.Targets), Policies: len(snapshot.Policies), Jobs: len(snapshot.Jobs)}
				counts.JobStates = map[string]int{"queued": 0, "running": 0, "reconciling": 0, "succeeded": 0, "failed": 0}
				for _, job := range snapshot.Jobs {
					if _, known := counts.JobStates[job.State]; known {
						counts.JobStates[job.State]++
					}
				}
			}
			_ = json.NewEncoder(w).Encode(struct {
				Build                  buildinfo.Info `json:"build"`
				Phase                  string         `json:"phase"`
				BackupReady            bool           `json:"backup_ready"`
				StateAvailable         bool           `json:"state_available"`
				ObjectCounts           *stateCounts   `json:"object_counts,omitempty"`
				AuditWitness           bool           `json:"audit_witness_configured,omitempty"`
				RecoveryAdministration bool           `json:"recovery_administration_only,omitempty"`
				AuditProgress          *auditProgress `json:"audit_progress,omitempty"`
			}{buildinfo.Current("urbackupos-server"), "development", false, persistent != nil, counts, witnessClient != nil, recoveryAdmin, progress})
		default:
			http.Error(w, "route not found", http.StatusNotFound)
		}
	})
	clientAuth := tls.RequireAndVerifyClientCert
	if testGate != nil && cfg.WebListen == "" {
		clientAuth = tls.VerifyClientCertIfGiven
	}
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}, ClientCAs: roots, ClientAuth: clientAuth, NextProtos: []string{"http/1.1"}, SessionTicketsDisabled: true,
		VerifyConnection: func(peer tls.ConnectionState) error {
			if testGate != nil && cfg.WebListen == "" && len(peer.PeerCertificates) == 0 {
				return nil
			}
			if recoveryAdmin {
				fp, err := verifyPeer(&peer)
				if err != nil || fp != recoveryFingerprint {
					return errors.New("fresh recovery administrator required")
				}
				return nil
			}
			if cfg.ManagedIdentities {
				_, err := verifyPeer(&peer)
				return err
			}
			_, err := authorize(context.Background(), &peer)
			return err
		},
	}
	if cfg.LocalJobs != nil && receiver != nil {
		for _, local := range cfg.LocalJobs.Bindings {
			for _, remote := range bindings {
				if local.SourceID == remote.SourceID || local.RepositoryID == remote.RepositoryID {
					return nil, errors.New("local jobs and receiver require disjoint object scopes")
				}
			}
		}
	}
	jobService, err = newLocalJobs(cfg, persistent, witnessClient, receiver, recoveryAdmin)
	if err != nil {
		return nil, err
	}
	var completion *agentCompletionService
	if cfg.AgentCompletion != nil {
		completion, err = newAgentCompletion(cfg, persistent, witnessClient, recoveryAdmin)
		if err != nil {
			return nil, err
		}
	}
	objects, gateway, err := openAgentRepositories(cfg, persistent, receiver)
	if err != nil {
		return nil, err
	}
	if gateway != nil {
		repositories = gateway
	}
	defer func() {
		if err != nil {
			closeAgentRepositories(objects, gateway)
		}
	}()
	if cfg.AgentDispatch != nil {
		dispatch, err = newAgentDispatch(cfg, persistent, recoveryAdmin)
		if err != nil {
			return nil, err
		}
	}
	if cfg.AgentPlans != nil && !recoveryAdmin {
		services := openAgentPlans(cfg, persistent, witnessClient, nativePlanOpener)
		plans = newAgentPlanOwner(cfg, persistent, witnessClient, services)
		plans.trial = updates.trial
		jobService, completion, dispatch, objects = services.jobs, services.completion, services.dispatch, services.objects
		if services.gateway != nil {
			repositories = services.gateway
		}
	}
	if browser != nil {
		browser.jobs, browser.plans = jobService, plans
		browser.localPlans, browser.remotePlans = map[string]bool{}, map[string]bool{}
		if jobService != nil {
			for _, id := range localJobPolicies(cfg.LocalJobs) {
				browser.localPlans[id] = true
			}
		}
		if cfg.AgentDispatch != nil && dispatch != nil {
			for id := range dispatch.policies {
				browser.remotePlans[id] = true
			}
		}
		if plans != nil && cfg.AgentPlans.Setup != nil {
			browser.poolCA = cfg.AgentPlans.Setup.CACertPath
			browser.computers = newComputerSetupOwner(cfg, persistent, plans, issuer, roots)
			browser.agentPackage = &agentPackage{directory: cfg.AgentPlans.ProgramDirectory}
			if cfg.WebListen != "" {
				browser.pairs = newPairOwner(browser.computers, browser.agentPackage, cfg.WebListen)
				browser.pairs.trial = updates.trial
			}
		}
		if plans != nil {
			browser.targetBuckets = map[string][]string{}
			for _, r := range plans.services.records {
				browser.targetBuckets[r.RepositoryID] = []string{r.Bucket}
			}
		}
	}
	var web *http.Server
	if cfg.WebListen != "" {
		// The console has its own small budget: password checks (argon2id)
		// must never take the agents' and API's request slots.
		webInflight := make(chan struct{}, 4)
		pairInflight := make(chan struct{}, 4) // computers never take the console's
		webHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("Strict-Transport-Security", "max-age=31536000")
			slots := webInflight
			pair := strings.HasPrefix(r.URL.Path, "/pair/") && browser.pairs != nil
			if pair {
				slots = pairInflight
			}
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
			default:
				http.Error(w, "server busy", http.StatusServiceUnavailable)
				return
			}
			if pair {
				browser.pairs.serve(w, r)
				return
			}
			if r.URL.Path != "/" && !strings.HasPrefix(r.URL.Path, "/admin/") {
				http.Error(w, "route not found", http.StatusNotFound)
				return
			}
			if cfg.ConsoleAccounts {
				browser.serveAccounts(w, r)
				return
			}
			browser.serveMode(w, r, testCaller, testGate)
		})
		fallback := cert
		webTLS := &tls.Config{MinVersion: tls.VersionTLS13, GetCertificate: func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
			// A call by address sends no name. A public certificate never fits
			// it, and a computer that is being connected trusts the server CA.
			if acmeManager != nil && hello.ServerName != "" {
				if current := acmeManager.Current(); current != nil {
					return current, nil
				}
			}
			return &fallback, nil
		}, ClientAuth: tls.NoClientCert, NextProtos: []string{"http/1.1"}, SessionTicketsDisabled: true}
		// A person waits up to 30 seconds for the next app code: a connection that
		// is closed just then loses the form.
		web = &http.Server{Addr: cfg.WebListen, Handler: webHandler, TLSConfig: webTLS, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 8 << 10, ErrorLog: log.New(io.Discard, "", 0)}
	}
	return &Server{followAddress: cfg.NetworkSpoolDir != "", acme: acmeManager, issuer: issuer, web: web, browser: browser, jobs: jobService, completion: completion, dispatch: dispatch, plans: plans, receiver: receiver, repositories: repositories, objects: objects, http: &http.Server{Addr: cfg.Listen, Handler: handler, TLSConfig: tlsConfig, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 8 << 10, ErrorLog: log.New(io.Discard, "", 0)}, state: persistent, witness: witnessClient, recoveryAdmin: recoveryAdmin, jobMetrics: metricState}, nil
}

// The policy and repositories come from a single durable snapshot, never
// from caller-provided source/repository headers or query parameters.
func serveJob(w http.ResponseWriter, r *http.Request, persistent *state.Store, principal access.Principal) {
	id := strings.TrimPrefix(r.URL.Path, "/api/v1/jobs/")
	deny := func() { http.Error(w, "job not found", http.StatusNotFound) }
	if !identifiers.Valid(id) || r.URL.RawPath != "" {
		deny()
		return
	}
	if persistent == nil {
		http.Error(w, "persistent state unavailable", http.StatusServiceUnavailable)
		return
	}
	snapshot, err := persistent.Snapshot(r.Context())
	if err != nil {
		http.Error(w, "persistent state unavailable", http.StatusServiceUnavailable)
		return
	}
	for _, job := range snapshot.Jobs {
		if job.ID != id {
			continue
		}
		for _, policy := range snapshot.Policies {
			if policy.ID != job.PolicyID {
				continue
			}
			scope := access.Scope{SourceID: policy.SourceID, RepositoryIDs: []string{policy.TargetID}}
			if job.ArchiveTargetID != "" {
				scope.RepositoryIDs = append(scope.RepositoryIDs, job.ArchiveTargetID)
			}
			if !principal.Allows(access.ReadObject, scope) {
				deny()
				return
			}
			_ = json.NewEncoder(w).Encode(job)
			return
		}
		break
	}
	deny()
}

type stateCounts struct {
	Sources   int            `json:"sources"`
	Targets   int            `json:"targets"`
	Policies  int            `json:"policies"`
	Jobs      int            `json:"jobs"`
	JobStates map[string]int `json:"job_states"`
}

type auditProgress struct {
	Epoch            int64 `json:"epoch"`
	VaultArchived    int64 `json:"vault_archived"`
	IdentityArchived int64 `json:"identity_archived"`
	VaultLocal       int64 `json:"vault_local"`
	IdentityLocal    int64 `json:"identity_local"`
	Pending          bool  `json:"publication_pending"`
	QuotaAlarm       bool  `json:"quota_alarm"`
}

func (s *Server) Close() error {
	err := s.http.Close()
	if s.web != nil {
		err = errors.Join(err, s.web.Close())
	}
	if s.browser != nil {
		s.browser.computers.close()
	}
	if s.dispatch != nil {
		err = errors.Join(err, s.dispatch.Close())
	}
	if s.completion != nil {
		err = errors.Join(err, s.completion.Close())
	}
	if s.jobs != nil {
		err = errors.Join(err, s.jobs.Close())
	}
	if s.repositories != nil {
		closeAgentRepositories(s.objects, s.repositories)
	}
	if s.receiver != nil {
		err = errors.Join(err, s.receiver.Close())
	}
	if s.state != nil && s.jobs.stopped() && s.completion.stopped() && s.dispatch.stopped() {
		err = errors.Join(err, s.state.Close())
	}
	return err
}

// Serve owns the supplied listener and closes it on context cancellation.
// Shutdown does not install a service or persist any business state.
func (s *Server) Serve(ctx context.Context, opened net.Listener) (serveErr error) {
	listener := pausable(opened)
	defer func() {
		if closeErr := s.Close(); closeErr != nil {
			serveErr = errors.Join(serveErr, closeErr)
		}
	}()
	if s.witness != nil {
		workerCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() {
			defer close(done)
			ticker := time.NewTicker(30 * time.Second)
			defer ticker.Stop()
			for {
				if workerCtx.Err() != nil {
					return
				}
				cycle, cancelCycle := context.WithTimeout(workerCtx, 25*time.Second)
				for attempt := 0; attempt < 8 && !(s.browser != nil && s.browser.updates.trial()); attempt++ {
					if s.state.PublishAudit(cycle, s.witness) != nil {
						break
					}
					info, e := s.state.AuditStatus(cycle)
					if e != nil || (info.VaultArchived >= info.VaultLocal && info.IdentityArchived >= info.IdentityLocal) {
						break
					}
				}
				cancelCycle()
				select {
				case <-workerCtx.Done():
					return
				case <-ticker.C:
				}
			}
		}()
		defer func() { cancel(); <-done }()
	}
	if s.acme != nil {
		acmeCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() {
			defer close(done)
			s.acme.Run(acmeCtx, func(message string) { fmt.Fprintln(os.Stderr, "server:", message) })
		}()
		defer func() { cancel(); <-done }()
	}
	if s.browser != nil && s.browser.hostMetrics.Load() != nil {
		metricsCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		sampler := s.browser.hostMetrics.Load()
		go func() { defer close(done); sampler.Run(metricsCtx) }()
		defer func() { cancel(); <-done }()
	}
	if s.browser != nil && !s.browser.recovery && len(s.browser.systemReporters()) != 0 {
		reporters := s.browser.systemReporters()
		systemCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() { defer close(done); s.browser.watchSystem(systemCtx, reporters, 5*time.Second) }()
		defer func() { cancel(); <-done }()
	}
	if s.browser != nil && !s.browser.recovery && s.browser.config != nil {
		copyCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() {
			defer close(done)
			s.browser.watchCopies(copyCtx, configCopyLook, func(message string) { fmt.Fprintln(os.Stderr, "server:", message) })
		}()
		defer func() { cancel(); <-done }()
	}
	if s.browser != nil && !s.browser.recovery && s.browser.notify != nil {
		notifyCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() {
			defer close(done)
			s.browser.notify.watch(notifyCtx, notifyEvery, func(message string) { fmt.Fprintln(os.Stderr, "server:", message) })
		}()
		defer func() { cancel(); <-done }()
	}
	if s.browser != nil && !s.browser.recovery && s.browser.search != nil && s.browser.updates.system.Version != 0 {
		searchCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() {
			defer close(done)
			s.browser.search.watch(searchCtx, searchLook, func(message string) { fmt.Fprintln(os.Stderr, "server:", message) })
		}()
		defer func() { cancel(); <-done }()
	}
	if s.browser != nil && !s.browser.recovery && s.browser.power != nil {
		powerCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		recall := func(context.Context) {}
		if s.dispatch != nil {
			recall = s.dispatch.recallUnstarted
		}
		go func() { defer close(done); s.browser.power.watch(powerCtx, time.Second, recall) }()
		defer func() { cancel(); <-done }()
	}
	if s.receiver != nil && !s.receiver.Available() {
		_ = listener.Close()
		return errors.New("native receiver unavailable")
	}
	if ctx.Err() != nil {
		_ = listener.Close()
		return ctx.Err()
	}
	jobCtx, stopJobs := context.WithCancel(ctx)
	defer stopJobs()
	// Plans start their owners behind the console; see agentPlanOwner.
	if s.plans == nil && s.jobs != nil {
		if err := s.jobs.start(jobCtx); err != nil {
			_ = listener.Close()
			return err
		}
	}
	if s.plans == nil && s.completion != nil {
		if err := s.completion.start(jobCtx); err != nil {
			_ = listener.Close()
			return err
		}
	}
	if s.plans == nil && s.dispatch != nil {
		if err := s.dispatch.start(jobCtx); err != nil {
			_ = listener.Close()
			return err
		}
	}
	if s.state != nil && s.jobMetrics != nil && !s.recoveryAdmin {
		stopMetrics := s.startJobMetrics(ctx)
		defer stopMetrics()
	}
	var jobsDone <-chan struct{}
	if s.plans == nil && s.jobs != nil {
		jobsDone = s.jobs.Done()
	}
	var completionDone <-chan struct{}
	if s.plans == nil && s.completion != nil {
		completionDone = s.completion.Done()
	}
	var dispatchDone <-chan struct{}
	if s.plans == nil && s.dispatch != nil {
		dispatchDone = s.dispatch.Done()
	}
	var plansDone chan error
	if s.plans != nil {
		plansDone = make(chan error, 1)
		joined := make(chan struct{})
		go func() { defer close(joined); plansDone <- s.plans.run(jobCtx) }()
		defer func() { stopJobs(); <-joined }()
	}
	var receiverDone <-chan struct{}
	if s.receiver != nil {
		receiverDone = s.receiver.Done()
	}
	webDone := make(chan error, 1)
	var webListener *pausedListener
	if s.web != nil {
		opened, err := s.sockets.Listen("web", s.web.Addr)
		if err != nil {
			_ = listener.Close()
			return errors.New("web listener unavailable")
		}
		webListener = pausable(opened)
		go func() {
			bounded := &limitedListener{Listener: webListener, Slots: make(chan struct{}, 64)}
			webDone <- s.web.Serve(tls.NewListener(bounded, s.web.TLSConfig))
		}()
		defer func() {
			limit, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if s.web.Shutdown(limit) != nil {
				_ = s.web.Close()
			}
		}()
	}
	stopped := make(chan struct{})
	shutdown := make(chan error, 1)
	drain := func() {
		listener.pause()
		if s.web != nil {
			webListener.pause()
		}
		time.Sleep(drainTime)
	}
	go func() {
		select {
		case <-ctx.Done():
			drain()
			limit, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			err := s.http.Shutdown(limit)
			if err != nil {
				_ = s.http.Close()
			}
			shutdown <- err
		case <-jobsDone:
			limit, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			e := s.http.Shutdown(limit)
			if e != nil {
				_ = s.http.Close()
			}
			if ctx.Err() == nil {
				e = errors.Join(e, errors.New("local job owner stopped unexpectedly"))
			}
			shutdown <- e
		case <-receiverDone:
			limit, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			e := s.http.Shutdown(limit)
			if e != nil {
				_ = s.http.Close()
			}
			if ctx.Err() == nil {
				e = errors.Join(e, errors.New("native receiver stopped unexpectedly"))
			}
			shutdown <- e
		case <-dispatchDone:
			limit, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			e := s.http.Shutdown(limit)
			if e != nil {
				_ = s.http.Close()
			}
			if ctx.Err() == nil {
				e = errors.Join(e, errors.New("agent dispatch owner stopped unexpectedly"))
			}
			shutdown <- e
		case planErr := <-plansDone:
			drain()
			limit, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			e := s.http.Shutdown(limit)
			if e != nil {
				_ = s.http.Close()
			}
			// ErrRestart alone says that everything ended in order.
			if ctx.Err() == nil && e == nil {
				e = planErr
			} else if ctx.Err() == nil {
				e = errors.Join(e, planErr)
			}
			shutdown <- e
		case <-completionDone:
			limit, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			e := s.http.Shutdown(limit)
			if e != nil {
				_ = s.http.Close()
			}
			if ctx.Err() == nil {
				e = errors.Join(e, errors.New("agent completion owner stopped unexpectedly"))
			}
			shutdown <- e
		case <-webDone:
			limit, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			e := s.http.Shutdown(limit)
			if e != nil {
				_ = s.http.Close()
			}
			if ctx.Err() == nil {
				e = errors.Join(e, errors.New("web listener stopped unexpectedly"))
			}
			shutdown <- e
		case <-stopped:
			shutdown <- nil
		}
	}()
	bounded := &limitedListener{Listener: listener, Slots: make(chan struct{}, 64)}
	err := s.http.Serve(tls.NewListener(bounded, s.http.TLSConfig))
	stopJobs()
	close(stopped)
	shutdownErr := <-shutdown
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		return errors.New("server listener stopped unexpectedly")
	}
	return shutdownErr
}

// UseSockets takes the listening sockets that systemd held since the last end
// of the service.
func (s *Server) UseSockets(sockets *heldsocket.Sockets) { s.sockets = sockets }

// AdoptSessions keeps the users of a server that ended with ErrRestart in this
// same process signed in.
func (s *Server) AdoptSessions(ended *Server) {
	if s.browser != nil && ended != nil && ended.browser != nil {
		s.browser.sessions.Adopt(ended.browser.sessions)
	}
}

func (s *Server) Run(ctx context.Context) error {
	listener, err := s.sockets.Listen("api", s.http.Addr)
	if err != nil {
		return errors.Join(errors.New("server listener unavailable"), s.Close())
	}
	addr, err := netip.ParseAddrPort(s.http.Addr)
	if err != nil || !addr.Addr().IsPrivate() || !s.followAddress {
		return s.Serve(ctx, listener)
	}
	serve, stop := context.WithCancel(ctx)
	defer stop()
	moved := make(chan bool, 1)
	go func() {
		gone := watchAddress(serve, addr.Addr(), SystemAddresses, 3*time.Second)
		if gone {
			stop()
		}
		moved <- gone
	}()
	err = s.Serve(serve, listener)
	stop()
	if <-moved {
		return errors.Join(ErrAddressMoved, err)
	}
	return err
}

type limitedListener = netguard.Listener
type limitedConn = netguard.Conn
