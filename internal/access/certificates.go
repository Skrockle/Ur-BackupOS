package access

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"time"
)

const (
	// MaxLifetime bounds every client certificate: administration, API, witness.
	MaxLifetime = 24 * time.Hour
	// MaxAgentLifetime bounds the certificate of a computer, which may be
	// switched off for weeks. Whether an identity is a computer is decided by
	// the state, never by its certificate.
	MaxAgentLifetime = 30 * 24 * time.Hour
)

func VerifyClientPEM(data []byte, roots *x509.CertPool, now time.Time) (Certificate, error) {
	return verifyPEM(data, roots, now, MaxLifetime)
}

// VerifyAgentPEM accepts the longer lifetime of a computer. Use it only where
// Certificate.Fits is checked against the stored role before it counts.
func VerifyAgentPEM(data []byte, roots *x509.CertPool, now time.Time) (Certificate, error) {
	return verifyPEM(data, roots, now, MaxAgentLifetime)
}

func verifyPEM(data []byte, roots *x509.CertPool, now time.Time, longest time.Duration) (Certificate, error) {
	reject := errors.New("client certificate file rejected")
	if len(data) > 16<<10 {
		return Certificate{}, reject
	}
	intermediates := x509.NewCertPool()
	var leaf *x509.Certificate
	count := 0
	for len(bytes.TrimSpace(data)) != 0 {
		block, rest := pem.Decode(data)
		if block == nil || block.Type != "CERTIFICATE" || len(block.Headers) != 0 {
			return Certificate{}, reject
		}
		data = rest
		count++
		if count > 5 {
			return Certificate{}, reject
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return Certificate{}, reject
		}
		if leaf == nil {
			leaf = cert
		} else {
			intermediates.AddCert(cert)
		}
	}
	return verify(leaf, roots, intermediates, now, longest)
}

// Certificate is created only after explicit CA/profile verification. It holds
// public identity metadata, never a private key or client-supplied role.
type Certificate struct {
	fingerprint         string
	notBefore, notAfter time.Time
}

func (c Certificate) Fingerprint() string  { return c.fingerprint }
func (c Certificate) NotBefore() time.Time { return c.notBefore }
func (c Certificate) NotAfter() time.Time  { return c.notAfter }
func (c Certificate) Valid(now time.Time) bool {
	return c.fingerprint != "" && !now.Before(c.notBefore) && now.Before(c.notAfter)
}

// Fits reports whether the lifetime is allowed for this role.
func (c Certificate) Fits(role Role) bool {
	longest := MaxLifetime
	if role == Agent {
		longest = MaxAgentLifetime
	}
	return c.notAfter.Sub(c.notBefore) <= longest
}

func VerifyClientCertificate(leaf *x509.Certificate, roots, intermediates *x509.CertPool, now time.Time) (Certificate, error) {
	return verify(leaf, roots, intermediates, now, MaxLifetime)
}

// VerifyAgentCertificate is VerifyAgentPEM for the certificate of a connection.
func VerifyAgentCertificate(leaf *x509.Certificate, roots, intermediates *x509.CertPool, now time.Time) (Certificate, error) {
	return verify(leaf, roots, intermediates, now, MaxAgentLifetime)
}

func verify(leaf *x509.Certificate, roots, intermediates *x509.CertPool, now time.Time, longest time.Duration) (Certificate, error) {
	reject := errors.New("client certificate profile or trust rejected")
	if leaf == nil || roots == nil || len(leaf.Raw) == 0 || len(leaf.Raw) > 16<<10 {
		return Certificate{}, reject
	}
	// Reparse public DER so mutable caller fields cannot override signed content.
	leaf, err := x509.ParseCertificate(leaf.Raw)
	if err != nil {
		return Certificate{}, reject
	}
	if leaf.IsCA || leaf.KeyUsage&x509.KeyUsageDigitalSignature == 0 || len(leaf.ExtKeyUsage) != 1 || leaf.ExtKeyUsage[0] != x509.ExtKeyUsageClientAuth || len(leaf.UnknownExtKeyUsage) != 0 || leaf.NotAfter.Sub(leaf.NotBefore) > longest {
		return Certificate{}, reject
	}
	if !AllowedPublicKey(leaf.PublicKey) {
		return Certificate{}, reject
	}
	if _, err = leaf.Verify(x509.VerifyOptions{Roots: roots, Intermediates: intermediates, CurrentTime: now, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
		return Certificate{}, reject
	}
	sum := sha256.Sum256(leaf.Raw)
	return Certificate{fingerprint: hex.EncodeToString(sum[:]), notBefore: leaf.NotBefore.UTC(), notAfter: leaf.NotAfter.UTC()}, nil
}

// AllowedPublicKey is shared by signed certificate verification and offline CSR
// issuance. Callers must parse DER and verify proof of possession before use.
func AllowedPublicKey(public any) bool {
	switch key := public.(type) {
	case *ecdsa.PublicKey:
		if key == nil || (key.Curve != elliptic.P256() && key.Curve != elliptic.P384()) {
			return false
		}
	case ed25519.PublicKey:
		if len(key) != ed25519.PublicKeySize {
			return false
		}
	case *rsa.PublicKey:
		if key == nil || key.N == nil || key.N.BitLen() < 2048 || key.N.BitLen() > 4096 {
			return false
		}
	default:
		return false
	}
	return true
}
