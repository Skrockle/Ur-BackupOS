// Package acmecert obtains and renews the web console's server certificate
// over ACME with the DNS-01 challenge (#105, stage 5). It only serves the
// browser listener: agent and API mTLS keep the appliance's own PKI. The
// ACME client is golang.org/x/crypto/acme; no own protocol code.
package acmecert

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/acme"

	"ur-backupos/internal/privatefs"
)

// Config is the private ACME section of the server configuration.
type Config struct {
	// DirectoryURL is the ACME directory, e.g. Let's Encrypt staging first.
	DirectoryURL string `json:"directory_url"`
	// Domain is the single DNS name of the console (no wildcard).
	Domain string `json:"domain"`
	// Contact is an optional e-mail address for the ACME account.
	Contact string `json:"contact,omitempty"`
	// StateDir is a private directory (0700) for account key, key and chain.
	StateDir string `json:"state_dir"`
	// DirectoryCAFile optionally pins the CA of the ACME directory's TLS
	// endpoint and of issued chains (test CAs such as Pebble). Empty means
	// the system roots.
	DirectoryCAFile string `json:"directory_ca_file,omitempty"`
	// PropagationSeconds waits after publishing the TXT record (default 30).
	PropagationSeconds int       `json:"propagation_seconds,omitempty"`
	DNS                DNSConfig `json:"dns"`
}

// DNSConfig names the DNS provider for the challenge record.
type DNSConfig struct {
	Provider  string `json:"provider"` // "cloudflare"
	ZoneID    string `json:"zone_id"`
	TokenFile string `json:"token_file"` // private file holding a zone-scoped DNS-edit token
}

// DNSProvider publishes and removes the _acme-challenge TXT record.
type DNSProvider interface {
	Present(ctx context.Context, fqdn, value string) error
	CleanUp(ctx context.Context, fqdn, value string) error
}

var errConfig = errors.New("invalid ACME configuration")

func validDomain(d string) bool {
	if len(d) == 0 || len(d) > 253 || d != strings.ToLower(d) || strings.HasPrefix(d, ".") || strings.HasSuffix(d, ".") || !strings.Contains(d, ".") {
		return false
	}
	for _, label := range strings.Split(d, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
				return false
			}
		}
	}
	return true
}

// Validate checks the configuration without touching the network.
func (c Config) Validate() error {
	u, err := url.Parse(c.DirectoryURL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Fragment != "" {
		return errConfig
	}
	if !validDomain(c.Domain) || !filepath.IsAbs(c.StateDir) || (c.DirectoryCAFile != "" && !filepath.IsAbs(c.DirectoryCAFile)) || c.PropagationSeconds < 0 || c.PropagationSeconds > 600 || len(c.Contact) > 254 || strings.ContainsAny(c.Contact, " \r\n:/") {
		return errConfig
	}
	switch c.DNS.Provider {
	case "cloudflare":
		if c.DNS.ZoneID == "" || len(c.DNS.ZoneID) > 32 || strings.Trim(c.DNS.ZoneID, "0123456789abcdef") != "" || !filepath.IsAbs(c.DNS.TokenFile) {
			return errConfig
		}
	default:
		return errConfig
	}
	return nil
}

// Manager holds the current certificate and renews it.
type Manager struct {
	cfg      Config
	provider DNSProvider
	http     *http.Client
	roots    *x509.CertPool // nil: system roots
	current  atomic.Pointer[tls.Certificate]
	mu       sync.Mutex // one Obtain at a time
	now      func() time.Time
}

// New opens the state directory and loads an existing certificate if it is
// valid for the domain. It does not contact the ACME server.
func New(cfg Config, provider DNSProvider) (*Manager, error) {
	if err := cfg.Validate(); err != nil || provider == nil {
		return nil, errConfig
	}
	info, err := os.Stat(cfg.StateDir)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0o077 != 0 {
		return nil, errors.New("ACME state directory must exist and be private (0700)")
	}
	m := &Manager{cfg: cfg, provider: provider, now: time.Now}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if cfg.DirectoryCAFile != "" {
		data, err := privatefs.ReadPrivate(cfg.DirectoryCAFile, 64<<10)
		if err != nil {
			return nil, errConfig
		}
		m.roots = x509.NewCertPool()
		if !m.roots.AppendCertsFromPEM(data) {
			return nil, errConfig
		}
		transport.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: m.roots}
	}
	m.http = &http.Client{Transport: transport, Timeout: 30 * time.Second}
	if cert, err := m.load(); err == nil {
		m.current.Store(cert)
	}
	return m, nil
}

// Current returns the current ACME certificate; nil means none yet
// and the caller falls back to the appliance's own server certificate.
func (m *Manager) Current() *tls.Certificate { return m.current.Load() }

// Due reports whether a new certificate is needed: none, or less than a
// third of its lifetime (at most 30 days) left.
func (m *Manager) Due(now time.Time) bool {
	cert := m.current.Load()
	if cert == nil || cert.Leaf == nil {
		return true
	}
	life := cert.Leaf.NotAfter.Sub(cert.Leaf.NotBefore)
	window := min(life/3, 30*24*time.Hour)
	return !now.Before(cert.Leaf.NotAfter.Add(-window))
}

func (m *Manager) path(name string) string { return filepath.Join(m.cfg.StateDir, name) }

func (m *Manager) load() (*tls.Certificate, error) {
	chain, err := readOwnerOnly(m.path("chain.pem"), 64<<10)
	if err != nil {
		return nil, err
	}
	key, err := readOwnerOnly(m.path("key.pem"), 16<<10)
	if err != nil {
		return nil, err
	}
	defer clear(key)
	cert, err := tls.X509KeyPair(chain, key)
	if err != nil {
		return nil, err
	}
	if err := m.verify(cert, m.now()); err != nil {
		return nil, err
	}
	return &cert, nil
}

// verify accepts only a currently valid chain for exactly the domain.
func (m *Manager) verify(cert tls.Certificate, now time.Time) error {
	if cert.Leaf == nil || len(cert.Certificate) == 0 {
		return errors.New("certificate rejected")
	}
	inter := x509.NewCertPool()
	for _, der := range cert.Certificate[1:] {
		c, err := x509.ParseCertificate(der)
		if err != nil {
			return errors.New("certificate rejected")
		}
		inter.AddCert(c)
	}
	if _, err := cert.Leaf.Verify(x509.VerifyOptions{DNSName: m.cfg.Domain, Roots: m.roots, Intermediates: inter, CurrentTime: now, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}); err != nil {
		return errors.New("certificate rejected")
	}
	return nil
}

func (m *Manager) accountKey() (crypto.Signer, error) {
	if _, err := os.Lstat(m.path("account.pem")); errors.Is(err, os.ErrNotExist) {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return nil, err
		}
		der, err := x509.MarshalPKCS8PrivateKey(key)
		if err != nil {
			return nil, err
		}
		if err := writeExclusive(m.path("account.pem"), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})); err != nil {
			return nil, err
		}
		return key, nil
	}
	data, err := readOwnerOnly(m.path("account.pem"), 16<<10)
	if err != nil {
		return nil, err
	}
	defer clear(data)
	block, _ := pem.Decode(data)
	if block == nil || block.Type != "PRIVATE KEY" {
		return nil, errors.New("ACME account key rejected")
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, errors.New("ACME account key rejected")
	}
	signer, ok := key.(crypto.Signer)
	if !ok {
		return nil, errors.New("ACME account key rejected")
	}
	return signer, nil
}

// Obtain runs one complete ACME order and swaps the certificate in. On any
// error the previous certificate stays in place and on disk.
func (m *Manager) Obtain(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	account, err := m.accountKey()
	if err != nil {
		return errors.New("ACME account key unavailable")
	}
	client := &acme.Client{Key: account, DirectoryURL: m.cfg.DirectoryURL, HTTPClient: m.http, UserAgent: "ur-backupos"}
	acct := &acme.Account{}
	if m.cfg.Contact != "" {
		acct.Contact = []string{"mailto:" + m.cfg.Contact}
	}
	if _, err := client.Register(ctx, acct, acme.AcceptTOS); err != nil && !errors.Is(err, acme.ErrAccountAlreadyExists) {
		return errors.New("ACME account registration failed")
	}
	order, err := client.AuthorizeOrder(ctx, acme.DomainIDs(m.cfg.Domain))
	if err != nil {
		return errors.New("ACME order failed")
	}
	fqdn := "_acme-challenge." + m.cfg.Domain + "."
	for _, authzURL := range order.AuthzURLs {
		authz, err := client.GetAuthorization(ctx, authzURL)
		if err != nil {
			return errors.New("ACME authorization unavailable")
		}
		if authz.Status == acme.StatusValid {
			continue
		}
		var challenge *acme.Challenge
		for _, c := range authz.Challenges {
			if c.Type == "dns-01" {
				challenge = c
			}
		}
		if challenge == nil {
			return errors.New("ACME server offers no dns-01 challenge")
		}
		value, err := client.DNS01ChallengeRecord(challenge.Token)
		if err != nil {
			return errors.New("ACME challenge record failed")
		}
		if err := m.provider.Present(ctx, fqdn, value); err != nil {
			return errors.New("DNS challenge record not published")
		}
		err = func() error {
			defer func() {
				cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
				defer cancel()
				_ = m.provider.CleanUp(cleanup, fqdn, value)
			}()
			wait := 30
			if m.cfg.PropagationSeconds != 0 {
				wait = m.cfg.PropagationSeconds
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Duration(wait) * time.Second):
			}
			if _, err := client.Accept(ctx, challenge); err != nil {
				return errors.New("ACME challenge not accepted")
			}
			if _, err := client.WaitAuthorization(ctx, authz.URI); err != nil {
				return errors.New("ACME authorization failed")
			}
			return nil
		}()
		if err != nil {
			return err
		}
	}
	finalize := order.FinalizeURL
	if ready, err := client.WaitOrder(ctx, order.URI); err != nil {
		return errors.New("ACME order not ready")
	} else if ready.FinalizeURL != "" {
		finalize = ready.FinalizeURL
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	csr, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{DNSNames: []string{m.cfg.Domain}}, key)
	if err != nil {
		return err
	}
	ders, _, err := client.CreateOrderCert(ctx, finalize, csr, true)
	if err != nil {
		// Some servers answer the finalize request without a Location
		// header; the order URL from AuthorizeOrder is the same order.
		if done, waitErr := client.WaitOrder(ctx, order.URI); waitErr == nil && done.Status == acme.StatusValid && done.CertURL != "" {
			ders, err = client.FetchCert(ctx, done.CertURL, true)
		}
	}
	if err != nil || len(ders) == 0 {
		return errors.New("ACME certificate not issued")
	}
	var chain bytes.Buffer
	for _, der := range ders {
		_ = pem.Encode(&chain, &pem.Block{Type: "CERTIFICATE", Bytes: der})
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	defer clear(keyPEM)
	defer clear(keyDER)
	cert, err := tls.X509KeyPair(chain.Bytes(), keyPEM)
	if err != nil || m.verify(cert, m.now()) != nil {
		return errors.New("issued certificate rejected")
	}
	// Key first, then chain: a crash in between leaves a pair that load()
	// rejects (key does not match), and the next run obtains a new one.
	if err := replace(m.path("key.pem"), keyPEM); err != nil {
		return errors.New("store certificate key")
	}
	if err := replace(m.path("chain.pem"), chain.Bytes()); err != nil {
		return errors.New("store certificate chain")
	}
	m.current.Store(&cert)
	return nil
}

// Run renews in the background: a check at start and every six hours, with
// a retry after one hour on failure. report receives short status texts
// without secrets.
func (m *Manager) Run(ctx context.Context, report func(string)) {
	for {
		next := 6 * time.Hour
		if m.Due(m.now()) {
			operation, cancel := context.WithTimeout(ctx, 10*time.Minute)
			err := m.Obtain(operation)
			cancel()
			if err != nil {
				report("ACME renewal failed: " + err.Error())
				next = time.Hour
			} else {
				report("ACME certificate valid until " + m.current.Load().Leaf.NotAfter.UTC().Format(time.RFC3339))
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(next):
		}
	}
}

// readOwnerOnly reads a private file that no group or other user can access.
func readOwnerOnly(path string, limit int) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 {
		return nil, errors.New("private file rejected")
	}
	return privatefs.ReadPrivate(path, limit)
}

func writeExclusive(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(path)
		return err
	}
	return privatefs.SyncDirectory(filepath.Dir(path))
}

// replace writes data to a new temporary file and renames it over path.
func replace(path string, data []byte) error {
	tmp := path + ".tmp"
	_ = os.Remove(tmp)
	if err := writeExclusive(tmp, data); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return privatefs.SyncDirectory(filepath.Dir(path))
}
