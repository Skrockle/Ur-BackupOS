package server

import (
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"math/big"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/access"
)

func TestManagedCertificateProfileAndSignedContent(t *testing.T) {
	_, ca, client, _ := fixture(t)
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(ca.certPEM)
	now := time.Now()
	leaf, err := x509.ParseCertificate(client.der)
	if err != nil {
		t.Fatal(err)
	}
	certificate, err := access.VerifyClientCertificate(leaf, roots, nil, now)
	if err != nil || certificate.Fingerprint() != fingerprint(client) {
		t.Fatal("valid signed client rejected", err)
	}
	leaf.IsCA = true
	leaf.NotAfter = now.Add(365 * 24 * time.Hour)
	leaf.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageAny}
	if verified, err := access.VerifyClientCertificate(leaf, roots, nil, now); err != nil || verified.Fingerprint() != certificate.Fingerprint() {
		t.Fatal("mutable unsigned fields overrode DER")
	}
	parent, err := x509.ParseCertificate(ca.der)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name     string
		usage    []x509.ExtKeyUsage
		ca       bool
		lifetime time.Duration
	}{
		{"server-only", []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, false, time.Hour},
		{"any", []x509.ExtKeyUsage{x509.ExtKeyUsageAny}, false, time.Hour},
		{"mixed", []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth}, false, time.Hour},
		{"ca", []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, true, time.Hour},
		{"long-lived", []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, false, 48 * time.Hour},
	} {
		t.Run(tc.name, func(t *testing.T) {
			template := &x509.Certificate{SerialNumber: big.NewInt(30), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: tc.usage, IsCA: tc.ca, BasicConstraintsValid: true, NotBefore: now.Add(-time.Minute), NotAfter: now.Add(tc.lifetime)}
			der, err := x509.CreateCertificate(rand.Reader, template, parent, leaf.PublicKey, ca.cert.PrivateKey)
			if err != nil {
				t.Fatal(err)
			}
			cert, err := x509.ParseCertificate(der)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = access.VerifyClientCertificate(cert, roots, nil, now); err == nil {
				t.Fatal("invalid managed client profile accepted")
			}
		})
	}
	leaf, _ = x509.ParseCertificate(client.der)
	for _, now := range []time.Time{now.Add(-24 * time.Hour), now.Add(24 * time.Hour)} {
		if _, err = access.VerifyClientCertificate(leaf, roots, nil, now); err == nil {
			t.Fatal("invalid certificate date accepted")
		}
	}
	if _, err = access.VerifyClientCertificate(leaf, x509.NewCertPool(), nil, time.Now()); err == nil {
		t.Fatal("unknown CA accepted")
	}
	for _, data := range [][]byte{[]byte("not PEM"), []byte(strings.Repeat("x", (16<<10)+1)), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: []byte("synthetic marker")})} {
		if _, err = access.VerifyClientPEM(data, roots, time.Now()); err == nil {
			t.Fatal("invalid PEM accepted")
		}
	}
}
