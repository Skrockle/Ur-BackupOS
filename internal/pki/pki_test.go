package pki

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/secrets"
)

func setup(t *testing.T) (base, identity, recipient string) {
	t.Helper()
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("native private file protection unqualified")
	}
	base = t.TempDir()
	keys := filepath.Join(base, "keys")
	if err := secrets.InitializeIdentity(keys); err != nil {
		t.Fatal(err)
	}
	return base, filepath.Join(keys, "identity.txt"), filepath.Join(keys, "recipient.txt")
}

func read(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestOfflineIssuanceAndEncryptedClient(t *testing.T) {
	base, identity, recipient := setup(t)
	ca, request, issued := filepath.Join(base, "ca"), filepath.Join(base, "request"), filepath.Join(base, "issued")
	if err := InitializeAuthority(ca, recipient); err != nil {
		t.Fatal(err)
	}
	if err := CreateRequest(request, recipient); err != nil {
		t.Fatal(err)
	}
	if err := Issue(ca, identity, filepath.Join(request, "request.pem"), issued); err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(read(t, filepath.Join(ca, "ca.pem"))) {
		t.Fatal("CA")
	}
	certPath := filepath.Join(issued, "certificate.pem")
	verified, err := access.VerifyClientPEM(read(t, certPath), roots, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if verified.NotAfter().Sub(verified.NotBefore()) > 13*time.Hour {
		t.Fatal("client lifetime")
	}
	client, err := LoadClient(request, identity, certPath, roots)
	if err != nil || client.PrivateKey == nil {
		t.Fatal("load encrypted TLS client", err)
	}
	for _, dir := range []string{ca, request, issued} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			data := read(t, filepath.Join(dir, entry.Name()))
			if bytes.Contains(data, []byte("PRIVATE KEY")) || bytes.Contains(data, []byte("AGE-SECRET-KEY-")) {
				t.Fatal("plaintext key on disk")
			}
		}
	}
	if err := InitializeAuthority(ca, recipient); err == nil {
		t.Fatal("replaced authority")
	}
	if err := Issue(ca, identity, filepath.Join(request, "request.pem"), issued); err == nil {
		t.Fatal("replaced issued certificate")
	}
	wrong := filepath.Join(base, "wrong")
	if err := secrets.InitializeIdentity(wrong); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadClient(request, filepath.Join(wrong, "identity.txt"), certPath, roots); err == nil {
		t.Fatal("wrong identity loaded")
	}
	if err := Issue(ca, filepath.Join(wrong, "identity.txt"), filepath.Join(request, "request.pem"), filepath.Join(base, "denied")); err == nil {
		t.Fatal("wrong issuer key")
	}
	if _, err := os.Lstat(filepath.Join(base, "denied")); !os.IsNotExist(err) {
		t.Fatal("invalid input created output")
	}
	second := filepath.Join(base, "second")
	if err := CreateRequest(second, recipient); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadClient(second, identity, certPath, roots); err == nil {
		t.Fatal("mismatched client key")
	}
	// A crash before the completion marker must not leave an accepted authority.
	if err := os.Remove(filepath.Join(ca, ".complete")); err != nil {
		t.Fatal(err)
	}
	if err := Issue(ca, identity, filepath.Join(request, "request.pem"), filepath.Join(base, "partial")); err == nil {
		t.Fatal("partial authority used")
	}
}

func TestCSRDoesNotGrantRolesOrCA(t *testing.T) {
	base, identity, recipient := setup(t)
	ca := filepath.Join(base, "ca")
	if err := InitializeAuthority(ca, recipient); err != nil {
		t.Fatal(err)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.CertificateRequest{Subject: pkix.Name{CommonName: "administrator", Organization: []string{"root"}}, DNSNames: []string{"privileged.example"}, ExtraExtensions: []pkix.Extension{{Id: []int{2, 5, 29, 19}, Critical: true, Value: []byte{0x30, 0x03, 0x01, 0x01, 0xff}}}}
	der, err := x509.CreateCertificateRequest(rand.Reader, template, key)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(base, "request.pem")
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der}), 0600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(base, "issued")
	if err := Issue(ca, identity, path, out); err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(read(t, filepath.Join(out, "certificate.pem")))
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if cert.IsCA || cert.Subject.CommonName != "Ur-BackupOS client" || len(cert.Subject.Organization) != 0 || len(cert.DNSNames) != 0 || cert.KeyUsage != x509.KeyUsageDigitalSignature || len(cert.ExtKeyUsage) != 1 || cert.ExtKeyUsage[0] != x509.ExtKeyUsageClientAuth {
		t.Fatal("CSR claims propagated")
	}
	// Tamper with the signature while retaining a parseable request.
	der[len(der)-1] ^= 1
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der}), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Issue(ca, identity, path, filepath.Join(base, "bad")); err == nil {
		t.Fatal("unsigned CSR accepted")
	}
}

func TestIssuerMismatchExpiryAndCorruption(t *testing.T) {
	base, identity, recipient := setup(t)
	ca, other, request := filepath.Join(base, "ca"), filepath.Join(base, "other"), filepath.Join(base, "request")
	for _, dir := range []string{ca, other} {
		if err := InitializeAuthority(dir, recipient); err != nil {
			t.Fatal(err)
		}
	}
	if err := CreateRequest(request, recipient); err != nil {
		t.Fatal(err)
	}
	csr := filepath.Join(request, "request.pem")
	certBlock, _ := pem.Decode(read(t, filepath.Join(ca, "ca.pem")))
	cert, err := x509.ParseCertificate(certBlock.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	for i, now := range []time.Time{cert.NotBefore.Add(-time.Second), cert.NotAfter, cert.NotAfter.Add(time.Hour)} {
		output := filepath.Join(base, []string{"early", "expired", "late"}[i])
		if err := issue(ca, identity, csr, output, now); err == nil {
			t.Fatal("issuer outside validity")
		}
		if _, err := os.Lstat(output); !os.IsNotExist(err) {
			t.Fatal("invalid issuer created output")
		}
	}
	capped := filepath.Join(base, "capped")
	if err := issue(ca, identity, csr, capped, cert.NotAfter.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(read(t, filepath.Join(capped, "certificate.pem")))
	leaf, err := x509.ParseCertificate(block.Bytes)
	if err != nil || !leaf.NotAfter.Equal(cert.NotAfter) {
		t.Fatal("leaf outlives authority", err)
	}
	original := read(t, filepath.Join(ca, "ca-key.age"))
	keyPath := filepath.Join(ca, "ca-key.age")
	if err := os.WriteFile(keyPath, read(t, filepath.Join(other, "ca-key.age")), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Issue(ca, identity, csr, filepath.Join(base, "mismatch")); err == nil {
		t.Fatal("mismatched CA pair accepted")
	}
	original[len(original)-1] ^= 1
	if err := os.WriteFile(keyPath, original, 0600); err != nil {
		t.Fatal(err)
	}
	if err := Issue(ca, identity, csr, filepath.Join(base, "corrupt")); err == nil {
		t.Fatal("corrupt encrypted CA accepted")
	}
}

func TestInvalidCSRInputs(t *testing.T) {
	base, identity, recipient := setup(t)
	ca := filepath.Join(base, "ca")
	if err := InitializeAuthority(ca, recipient); err != nil {
		t.Fatal(err)
	}
	weak, err := ecdsa.GenerateKey(elliptic.P521(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	weakCSR, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{}, weak)
	if err != nil {
		t.Fatal(err)
	}
	valid, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{}, valid)
	if err != nil {
		t.Fatal(err)
	}
	public := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der})
	// encoding/pem can skip a malformed first block and decode a later valid
	// block. Our single-document input contract must reject that ambiguity.
	ambiguous := append([]byte("-----BEGIN CERTIFICATE REQUEST-----\n!\n-----END CERTIFICATE REQUEST-----\n"), public...)
	if err := os.WriteFile(filepath.Join(base, "ambiguous.pem"), ambiguous, 0600); err != nil {
		t.Fatal(err)
	}
	if err := Issue(ca, identity, filepath.Join(base, "ambiguous.pem"), filepath.Join(base, "ambiguous-output")); err == nil {
		t.Fatal("skipped malformed first CSR block")
	}
	for i, input := range [][]byte{pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: weakCSR}), append(bytes.Clone(public), public...), append([]byte("unexpected prefix\n"), public...), append(bytes.Clone(public), []byte("garbage")...), bytes.Repeat([]byte("x"), (16<<10)+1), []byte("invalid CSR")} {
		path := filepath.Join(base, "csr")
		if err := os.WriteFile(path, input, 0600); err != nil {
			t.Fatal(err)
		}
		output := filepath.Join(base, string(rune('a'+i)))
		if err := Issue(ca, identity, path, output); err == nil {
			t.Fatal("invalid CSR accepted")
		}
		if _, err := os.Lstat(output); !os.IsNotExist(err) {
			t.Fatal("bad request created output")
		}
	}
}
