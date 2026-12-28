// Package pki provides client-CA issuance. The offline root (and the legacy
// single-tier CA) never reach the network server; only the narrow appliance
// intermediate of the two-tier profile is loaded there (see intermediate.go).
// Signing keys use standard PKCS#8 in age.
package pki

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/secrets"
)

func serial() (*big.Int, error) {
	// A nonzero 159-bit random positive serial, within X.509's 20-octet limit.
	n, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 159))
	if err != nil {
		return nil, errors.New("generate certificate serial")
	}
	return n.Add(n, big.NewInt(1)), nil
}

func encryptedKey(key crypto.Signer, recipientFile string) ([]byte, error) {
	recipient, err := secrets.ReadRecipient(recipientFile)
	if err != nil {
		return nil, err
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, errors.New("encode signing key")
	}
	defer clear(der)
	return secrets.Seal(der, recipient)
}

func parseKey(encrypted []byte, identityFile string) (crypto.Signer, error) {
	identity, err := secrets.ReadIdentity(identityFile)
	if err != nil {
		return nil, err
	}
	der, err := secrets.Unseal(encrypted, identity)
	if err != nil {
		return nil, err
	}
	defer clear(der)
	key, err := x509.ParsePKCS8PrivateKey(der)
	if err != nil {
		return nil, errors.New("signing key rejected")
	}
	signer, ok := key.(crypto.Signer)
	if !ok || !access.AllowedPublicKey(signer.Public()) {
		return nil, errors.New("signing key profile rejected")
	}
	return signer, nil
}

func encode(kind string, der []byte) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: der})
}

func decode(data []byte, kind string) ([]byte, error) {
	data = bytes.TrimSpace(data)
	// pem.Decode searches past malformed blocks. Require exactly one envelope
	// before decoding so invalid-prefix + valid-document inputs cannot pass.
	if bytes.Count(data, []byte("-----BEGIN ")) != 1 || bytes.Count(data, []byte("-----END ")) != 1 {
		return nil, errors.New("public key document rejected")
	}
	if len(data) == 0 || len(data) > 16<<10 || (!bytes.HasPrefix(data, []byte("-----BEGIN "+kind+"-----\n")) && !bytes.HasPrefix(data, []byte("-----BEGIN "+kind+"-----\r\n"))) {
		return nil, errors.New("public key document rejected")
	}
	block, rest := pem.Decode(data)
	if block == nil || block.Type != kind || len(block.Headers) != 0 || len(bytes.TrimSpace(rest)) != 0 {
		return nil, errors.New("public key document rejected")
	}
	return block.Bytes, nil
}

func InitializeAuthority(destination, recipientFile string) error {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return errors.New("generate authority key")
	}
	encrypted, err := encryptedKey(key, recipientFile)
	if err != nil {
		return err
	}
	number, err := serial()
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	template := &x509.Certificate{SerialNumber: number, Subject: pkix.Name{CommonName: "Ur-BackupOS offline client CA"}, NotBefore: now.Add(-time.Minute), NotAfter: now.AddDate(5, 0, 0), IsCA: true, BasicConstraintsValid: true, MaxPathLenZero: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign}
	der, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	if err != nil {
		return errors.New("create authority certificate")
	}
	return privatefs.CreateBundle(destination, "client-ca-v1", map[string][]byte{"ca.pem": encode("CERTIFICATE", der), "ca-key.age": encrypted})
}

func CreateRequest(destination, recipientFile string) error {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return errors.New("generate client key")
	}
	encrypted, err := encryptedKey(key, recipientFile)
	if err != nil {
		return err
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: "Ur-BackupOS client"}}, key)
	if err != nil {
		return errors.New("create certificate request")
	}
	return privatefs.CreateBundle(destination, "client-request-v1", map[string][]byte{"request.pem": encode("CERTIFICATE REQUEST", der), "client-key.age": encrypted})
}

func sameKey(a, b any) bool {
	left, err := x509.MarshalPKIXPublicKey(a)
	if err != nil {
		return false
	}
	right, err := x509.MarshalPKIXPublicKey(b)
	return err == nil && bytes.Equal(left, right)
}

func loadAuthority(directory, identityFile string, now time.Time) (*x509.Certificate, crypto.Signer, error) {
	reject := errors.New("authority certificate or key rejected")
	files, err := privatefs.ReadBundle(directory, "client-ca-v1", []string{"ca.pem", "ca-key.age"})
	if err != nil {
		return nil, nil, err
	}
	der, err := decode(files["ca.pem"], "CERTIFICATE")
	if err != nil {
		return nil, nil, reject
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, nil, reject
	}
	if !cert.IsCA || !cert.BasicConstraintsValid || !cert.MaxPathLenZero || cert.MaxPathLen != 0 || cert.KeyUsage != x509.KeyUsageCertSign|x509.KeyUsageCRLSign || len(cert.ExtKeyUsage) != 0 || len(cert.UnknownExtKeyUsage) != 0 || len(cert.UnhandledCriticalExtensions) != 0 || now.Before(cert.NotBefore) || !now.Before(cert.NotAfter) || !access.AllowedPublicKey(cert.PublicKey) || cert.CheckSignatureFrom(cert) != nil || !bytes.Equal(cert.RawSubject, cert.RawIssuer) {
		return nil, nil, reject
	}
	key, err := parseKey(files["ca-key.age"], identityFile)
	if err != nil {
		return nil, nil, err
	}
	if !sameKey(cert.PublicKey, key.Public()) {
		return nil, nil, reject
	}
	return cert, key, nil
}

func Issue(authorityDirectory, identityFile, requestFile, destination string) error {
	return issue(authorityDirectory, identityFile, requestFile, destination, time.Now().UTC())
}

func issue(authorityDirectory, identityFile, requestFile, destination string, now time.Time) error {
	data, err := privatefs.ReadPrivate(requestFile, 16<<10)
	if err != nil {
		return err
	}
	der, err := decode(data, "CERTIFICATE REQUEST")
	if err != nil {
		return err
	}
	request, err := x509.ParseCertificateRequest(der)
	if err != nil || !access.AllowedPublicKey(request.PublicKey) || request.CheckSignature() != nil {
		return errors.New("certificate request signature or key rejected")
	}
	ca, key, err := loadAuthority(authorityDirectory, identityFile, now)
	if err != nil {
		return err
	}
	number, err := serial()
	if err != nil {
		return err
	}
	expires := now.Add(12 * time.Hour)
	if ca.NotAfter.Before(expires) {
		expires = ca.NotAfter
	}
	notBefore := now.Add(-30 * time.Second)
	if ca.NotBefore.After(notBefore) {
		notBefore = ca.NotBefore
	}
	template := &x509.Certificate{SerialNumber: number, Subject: pkix.Name{CommonName: "Ur-BackupOS client"}, NotBefore: notBefore, NotAfter: expires, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	// Never copy CSR names, extensions, attributes or role claims into the leaf.
	signed, err := x509.CreateCertificate(rand.Reader, template, ca, request.PublicKey, key)
	if err != nil {
		return errors.New("issue client certificate")
	}
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	public := encode("CERTIFICATE", signed)
	if _, err = access.VerifyClientPEM(public, roots, now); err != nil {
		return errors.New("issued certificate verification failed")
	}
	return privatefs.CreateBundle(destination, "client-certificate-v1", map[string][]byte{"certificate.pem": public})
}

// LoadClient decrypts only in memory and verifies both trust/profile and key
// correspondence before returning a TLS client identity. No plaintext fallback.
// Only the agent uses it, so the longer lifetime of a computer is accepted; the
// server compares every certificate with the stored role.
func LoadClient(requestDirectory, identityFile, certificateFile string, roots *x509.CertPool) (tls.Certificate, error) {
	reject := errors.New("encrypted client identity rejected")
	files, err := privatefs.ReadBundle(requestDirectory, "client-request-v1", []string{"request.pem", "client-key.age"})
	if err != nil {
		return tls.Certificate{}, err
	}
	public, err := privatefs.ReadPrivate(certificateFile, 16<<10)
	if err != nil {
		return tls.Certificate{}, err
	}
	if _, err = access.VerifyAgentPEM(public, roots, time.Now()); err != nil {
		return tls.Certificate{}, reject
	}
	key, err := parseKey(files["client-key.age"], identityFile)
	if err != nil {
		return tls.Certificate{}, err
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return tls.Certificate{}, reject
	}
	defer clear(der)
	private := encode("PRIVATE KEY", der)
	defer clear(private)
	cert, err := tls.X509KeyPair(public, private)
	if err != nil {
		return tls.Certificate{}, reject
	}
	// The stored CSR must also remain bound to the same locally generated key.
	csrDER, err := decode(files["request.pem"], "CERTIFICATE REQUEST")
	if err != nil {
		return tls.Certificate{}, reject
	}
	request, err := x509.ParseCertificateRequest(csrDER)
	if err != nil || request.CheckSignature() != nil || !sameKey(request.PublicKey, key.Public()) {
		return tls.Certificate{}, reject
	}
	return cert, nil
}
