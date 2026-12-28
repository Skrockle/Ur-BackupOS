package main

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"ur-backupos/internal/pki"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/server"
)

const (
	applianceServerCA  = "server-ca"
	applianceTLSBundle = "web-tls"
	applianceTLSKind   = "appliance-server-tls-v1"
	// A leaf that expires sooner is replaced at the next server start.
	serverLeafReserve = 180 * 24 * time.Hour
)

// Later certificates get their own bundle; the configuration names the one in
// use, so replacing server.json is the single commit point.
var issuedTLSBundle = regexp.MustCompile(`^web-tls-[0-9]{1,20}$`)

type applianceAddressReport struct {
	Changed     bool   `json:"changed"`
	ListenIP    string `json:"listen_ip"`
	WebURL      string `json:"web_url"`
	TLSSHA256   string `json:"web_certificate_sha256"`
	ServerCA256 string `json:"server_ca_sha256,omitempty"`
}

// runApplianceAddress carries the server along with the address of the
// appliance. It runs before every server start, as the service user:
//
//	appliance-address --config <server.json> [--enable-server-ca]
//
// The configured address stays while an interface has it. Otherwise the one
// private IPv4 address becomes the listen address and gets a certificate from
// the server CA. An appliance without a server CA keeps its old certificate
// until its address changes (that certificate is useless then) or until
// --enable-server-ca switches it on purpose.
func runApplianceAddress(_ context.Context, args []string, out io.Writer) error {
	flags := flag.NewFlagSet("appliance-address", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	path := flags.String("config", "", "owner-only server configuration")
	enable := flags.Bool("enable-server-ca", false, "replace a self-signed certificate on purpose")
	if flags.Parse(args) != nil || flags.NArg() != 0 || !filepath.IsAbs(*path) || filepath.Base(*path) != applianceConfig {
		return errors.New("usage: appliance-address --config <absolute server.json> [--enable-server-ca]")
	}
	addrs, err := interfaceAddrs()
	if err != nil {
		return errors.New("read network interfaces")
	}
	report, err := applianceAddress(*path, addrs, *enable, time.Now().UTC())
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(report)
}

func applianceAddress(configPath string, addrs []netip.Addr, enable bool, now time.Time) (applianceAddressReport, error) {
	var report applianceAddressReport
	cfg, err := readServerConfig(configPath)
	if err != nil {
		return report, err
	}
	listen, err := netip.ParseAddrPort(cfg.Listen)
	if err != nil {
		return report, errors.New("invalid listen address")
	}
	ip := listen.Addr()
	present := ip.IsLoopback()
	for _, addr := range addrs {
		present = present || addr == ip
	}
	if !present {
		if ip, err = server.PickListenAddress(addrs); err != nil {
			return report, err
		}
	}
	dir := filepath.Dir(configPath)
	adoptIssuer(&cfg, configPath, now)
	needed := !present || enable && cfg.ServerCAFile == ""
	mark := filepath.Join(dir, server.RenewMark)
	_, markErr := os.Lstat(mark)
	due := cfg.ServerCAFile != "" && (markErr == nil || !leafUsable(cfg, ip, now))
	if needed || due {
		next, err := issueServerCertificate(cfg, dir, listen, ip, now)
		if err == nil {
			err = publishConfiguration(configPath, next)
		}
		if err == nil {
			cfg, report.Changed = next, true
			_ = os.Remove(mark)
			dropSupersededTLS(dir, filepath.Base(filepath.Dir(cfg.CertificateFile)))
		} else if needed {
			return report, err
		}
		// A renewal that fails must not stop a server whose address still
		// fits; the server itself refuses an unusable certificate.
	}
	report.ListenIP, report.WebURL = ip.String(), cfg.BrowserOrigin
	if report.TLSSHA256, err = certificateSum(cfg.CertificateFile); err != nil {
		return report, err
	}
	if cfg.ServerCAFile != "" {
		if report.ServerCA256, err = certificateSum(cfg.ServerCAFile); err != nil {
			return report, err
		}
	}
	return report, nil
}

// adoptIssuer takes over the issuer that the console had renewed with the key
// on paper. One that does not fit is dropped; the old one stays in use.
func adoptIssuer(cfg *server.Config, configPath string, now time.Time) {
	dir := filepath.Dir(configPath)
	next := filepath.Join(dir, server.NextIssuer)
	if _, err := os.Lstat(next); err != nil || cfg.ClientIssuer == nil {
		return
	}
	issuer, roots := *cfg.ClientIssuer, x509.NewCertPool()
	ca, err := privatefs.ReadPrivate(cfg.ClientCAFile, 16<<10)
	if err == nil && roots.AppendCertsFromPEM(ca) {
		_, err = pki.LoadIntermediate(issuer.RequestDir, issuer.IdentityFile, filepath.Join(next, "intermediate.pem"), roots, now)
	}
	if err != nil {
		_ = os.RemoveAll(next)
		return
	}
	bundle := filepath.Join(dir, "intermediate-"+now.Format("20060102150405"))
	if os.Rename(next, bundle) != nil {
		return
	}
	issuer.CertificateFile = filepath.Join(bundle, "intermediate.pem")
	changed := *cfg
	changed.ClientIssuer = &issuer
	if publishConfiguration(configPath, changed) != nil {
		_ = os.Rename(bundle, next)
		return
	}
	*cfg = changed
}

// issueServerCertificate returns the configuration for the address with a new
// certificate on disk. Nothing uses it until the configuration is published.
func issueServerCertificate(cfg server.Config, dir string, listen netip.AddrPort, ip netip.Addr, now time.Time) (server.Config, error) {
	web, err := netip.ParseAddrPort(cfg.WebListen)
	if err != nil || web.Addr() != listen.Addr() {
		return cfg, errors.New("not an appliance configuration")
	}
	if bundle := filepath.Dir(cfg.CertificateFile); filepath.Dir(bundle) != dir || (filepath.Base(bundle) != applianceTLSBundle && !issuedTLSBundle.MatchString(filepath.Base(bundle))) {
		return cfg, errors.New("server certificate is not managed by the appliance")
	}
	ca := filepath.Join(dir, applianceServerCA)
	if _, err = os.Lstat(ca); errors.Is(err, os.ErrNotExist) && cfg.ServerCAFile == "" {
		if err = pki.InitializeServerCA(ca, now); err != nil {
			return cfg, err
		}
	}
	certPEM, keyPEM, err := pki.IssueServer(ca, ip, server.OwnNames(), now)
	if err != nil {
		return cfg, err
	}
	bundle, err := newTLSBundle(dir, certPEM, keyPEM, now)
	if err != nil {
		return cfg, err
	}
	oldOrigin := "https://" + cfg.WebListen
	cfg.ServerCAFile = filepath.Join(ca, "ca.pem")
	cfg.CertificateFile, cfg.KeyFile = filepath.Join(bundle, "server.pem"), filepath.Join(bundle, "server-key.pem")
	cfg.Listen = netip.AddrPortFrom(ip, listen.Port()).String()
	cfg.WebListen = netip.AddrPortFrom(ip, web.Port()).String()
	if cfg.BrowserOrigin == oldOrigin {
		// With ACME the origin is the certificate's name and stays.
		cfg.BrowserOrigin = "https://" + cfg.WebListen
	}
	return cfg, nil
}

func publishConfiguration(path string, cfg server.Config) error {
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return errors.New("encode configuration")
	}
	return replacePrivateFile(path, append(data, '\n'))
}

// leafUsable says whether the certificate in use still belongs to its CA and
// this address, carries the names of the appliance and has enough time left.
func leafUsable(cfg server.Config, ip netip.Addr, now time.Time) bool {
	pair, err := tls.LoadX509KeyPair(cfg.CertificateFile, cfg.KeyFile)
	if err != nil {
		return false
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return false
	}
	ca, err := privatefs.ReadPrivate(cfg.ServerCAFile, 16<<10)
	if err != nil {
		return false
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(ca) {
		return false
	}
	_, err = leaf.Verify(x509.VerifyOptions{Roots: roots, DNSName: ip.String(), CurrentTime: now})
	for _, name := range server.OwnNames() {
		if leaf.VerifyHostname(name) != nil {
			return false
		}
	}
	return err == nil && leaf.NotAfter.Sub(now) > serverLeafReserve
}

func newTLSBundle(dir string, certPEM, keyPEM []byte, now time.Time) (string, error) {
	path := filepath.Join(dir, applianceTLSBundle+"-"+now.Format("20060102150405"))
	for try := 0; ; try++ {
		if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
			break
		}
		if try == 60 {
			return "", errors.New("no free certificate directory")
		}
		now = now.Add(time.Second)
		path = filepath.Join(dir, applianceTLSBundle+"-"+now.Format("20060102150405"))
	}
	return path, privatefs.CreateBundle(path, applianceTLSKind, map[string][]byte{"server.pem": certPEM, "server-key.pem": keyPEM})
}

// dropSupersededTLS removes bundles this command issued earlier. The first
// certificate and the CA stay. Leftovers are harmless, so errors are ignored.
func dropSupersededTLS(dir, current string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.IsDir() && entry.Name() != current && issuedTLSBundle.MatchString(entry.Name()) {
			_ = os.RemoveAll(filepath.Join(dir, entry.Name()))
		}
	}
}

func certificateSum(path string) (string, error) {
	data, err := privatefs.ReadPrivate(path, 16<<10)
	if err != nil {
		return "", errors.New("read certificate")
	}
	return pemSum(data)
}

func pemSum(data []byte) (string, error) {
	cert, err := firstCertificate(data)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(cert.Raw)
	return hex.EncodeToString(sum[:]), nil
}

// replacePrivateFile swaps an existing private file in one step.
func replacePrivateFile(name string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(name), "."+filepath.Base(name)+"-*")
	if err != nil {
		return errors.New("create configuration")
	}
	defer os.Remove(f.Name())
	_, writeErr := f.Write(data)
	syncErr := f.Sync()
	if closeErr := f.Close(); writeErr != nil || syncErr != nil || closeErr != nil {
		return errors.New("write configuration")
	}
	if err = os.Rename(f.Name(), name); err != nil {
		return errors.New("publish configuration")
	}
	return privatefs.SyncDirectory(filepath.Dir(name))
}
