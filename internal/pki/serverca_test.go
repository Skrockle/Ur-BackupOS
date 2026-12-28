package pki

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/testsupport"
)

func serverCAFixture(t *testing.T, now time.Time) (string, *x509.CertPool) {
	t.Helper()
	if !privatefs.Supported() {
		t.Skip("private files unsupported")
	}
	dir := filepath.Join(testsupport.TempDir(t), "server-ca")
	if err := InitializeServerCA(dir, now); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "ca.pem"))
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(data) {
		t.Fatal("CA not readable")
	}
	return dir, pool
}

func TestServerCAIssuesServerLeavesThatOnlyItsOwnCAConfirms(t *testing.T) {
	now := time.Now().UTC()
	dir, roots := serverCAFixture(t, now)
	_, foreign := serverCAFixture(t, now)
	seen := map[string]bool{}
	for _, address := range []string{"192.168.1.20", "10.0.0.5"} {
		cert, key, err := IssueServer(dir, netip.MustParseAddr(address), nil, now)
		if err != nil {
			t.Fatal(err)
		}
		pair, err := tls.X509KeyPair(cert, key)
		if err != nil {
			t.Fatal(err)
		}
		leaf, err := x509.ParseCertificate(pair.Certificate[0])
		if err != nil {
			t.Fatal(err)
		}
		if _, err = leaf.Verify(x509.VerifyOptions{Roots: roots, DNSName: address}); err != nil {
			t.Fatal(err)
		}
		if _, err = leaf.Verify(x509.VerifyOptions{Roots: roots, DNSName: "192.168.1.99"}); err == nil {
			t.Fatal("certificate valid for a foreign address")
		}
		if _, err = leaf.Verify(x509.VerifyOptions{Roots: foreign, DNSName: address}); err == nil {
			t.Fatal("foreign CA confirmed the certificate")
		}
		if _, err = leaf.Verify(x509.VerifyOptions{Roots: roots, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err == nil {
			t.Fatal("server certificate usable as client certificate")
		}
		if seen[string(key)] {
			t.Fatal("server key reused")
		}
		seen[string(key)] = true
	}
}

func TestServerCARefusesPublicAddressesDamageAndExpiry(t *testing.T) {
	now := time.Now().UTC()
	dir, _ := serverCAFixture(t, now)
	for _, address := range []string{"203.0.113.5", "0.0.0.0", "fd00::1"} {
		if _, _, err := IssueServer(dir, netip.MustParseAddr(address), nil, now); err == nil {
			t.Fatal("issued for", address)
		}
	}
	ip := netip.MustParseAddr("192.168.1.20")
	if _, _, err := IssueServer(dir, ip, nil, now.AddDate(serverCALifetime, 0, 1)); err == nil {
		t.Fatal("expired CA still issues")
	}
	if err := InitializeServerCA(dir, now); err == nil {
		t.Fatal("existing CA replaced")
	}
	other, _ := serverCAFixture(t, now)
	key, err := os.ReadFile(filepath.Join(other, "ca-key.pem"))
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "ca-key.pem"), key, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err = IssueServer(dir, ip, nil, now); err == nil {
		t.Fatal("foreign CA key accepted")
	}
}

func TestServerCertificateCarriesLocalNames(t *testing.T) {
	now, dir := time.Now().UTC(), filepath.Join(testsupport.TempDir(t), "ca")
	if err := InitializeServerCA(dir, now); err != nil {
		t.Fatal(err)
	}
	ip := netip.MustParseAddr("192.168.1.20")
	data, _, err := IssueServer(dir, ip, []string{"keller-nas", "keller-nas.local"}, now)
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(data)
	leaf, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	ca, _, err := loadServerCA(dir, now)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	for _, name := range []string{"192.168.1.20", "keller-nas", "keller-nas.local"} {
		if _, err = leaf.Verify(x509.VerifyOptions{Roots: roots, DNSName: name}); err != nil {
			t.Fatal(name, err)
		}
	}
	for _, name := range []string{"example.org", "a.b.local", "*.local", "Keller", ".local", ""} {
		if _, _, err = IssueServer(dir, ip, []string{name}, now); err == nil {
			t.Fatal("signed for", name)
		}
	}
}
