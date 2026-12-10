package pki

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"path/filepath"
	"testing"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/secrets"
)

func TestTwoTierRootSignsApplianceIntermediate(t *testing.T) {
	base, rootIdentity, rootRecipient := setup(t)
	// The appliance has its own age identity; the root key never sees it.
	applianceKeys := filepath.Join(base, "appliance-keys")
	if err := secrets.InitializeIdentity(applianceKeys); err != nil {
		t.Fatal(err)
	}
	applianceIdentity, applianceRecipient := filepath.Join(applianceKeys, "identity.txt"), filepath.Join(applianceKeys, "recipient.txt")
	root, request, issued := filepath.Join(base, "root"), filepath.Join(base, "intermediate-request"), filepath.Join(base, "intermediate")
	if err := InitializeRoot(root, rootRecipient); err != nil {
		t.Fatal(err)
	}
	if err := CreateIntermediateRequest(request, applianceRecipient); err != nil {
		t.Fatal(err)
	}
	// The legacy single-tier issuer refuses the two-tier root bundle.
	if err := Issue(root, rootIdentity, filepath.Join(request, "request.pem"), filepath.Join(base, "wrong")); err == nil {
		t.Fatal("legacy issuer accepted the two-tier root")
	}
	// The appliance identity cannot unlock the root key.
	if err := IssueIntermediate(root, applianceIdentity, filepath.Join(request, "request.pem"), filepath.Join(base, "wrong2")); err == nil {
		t.Fatal("root key opened with the wrong identity")
	}
	if err := IssueIntermediate(root, rootIdentity, filepath.Join(request, "request.pem"), issued); err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(read(t, filepath.Join(root, "ca.pem"))) {
		t.Fatal("root")
	}
	now := time.Now().UTC()
	certFile := filepath.Join(issued, "intermediate.pem")
	if _, err := LoadIntermediate(request, rootIdentity, certFile, roots, now); err == nil {
		t.Fatal("intermediate key opened with the root identity")
	}
	if _, err := LoadIntermediate(request, applianceIdentity, certFile, x509.NewCertPool(), now); err == nil {
		t.Fatal("intermediate accepted without its root")
	}
	if _, err := LoadIntermediate(request, applianceIdentity, certFile, roots, now.Add(400*24*time.Hour)); err == nil {
		t.Fatal("expired intermediate accepted")
	}
	inter, err := LoadIntermediate(request, applianceIdentity, certFile, roots, now)
	if err != nil {
		t.Fatal(err)
	}
	if d := inter.NotAfter().Sub(now); d > intermediateLifetime || d < intermediateLifetime-time.Hour {
		t.Fatal("intermediate lifetime", d)
	}
	agent, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if _, err := inter.IssueClient(agent.Public(), 25*time.Hour, now); err == nil {
		t.Fatal("leaf beyond the identity contract issued")
	}
	weak, _ := ecdsa.GenerateKey(elliptic.P224(), rand.Reader)
	if _, err := inter.IssueClient(weak.Public(), time.Hour, now); err == nil {
		t.Fatal("weak key issued")
	}
	chain, err := inter.IssueClient(agent.Public(), MaxLeafLifetime, now)
	if err != nil {
		t.Fatal(err)
	}
	// Leaf plus intermediate verify against the root alone, as on the mTLS listener.
	verified, err := access.VerifyClientPEM(chain, roots, now)
	if err != nil {
		t.Fatal(err)
	}
	if verified.NotAfter().Sub(verified.NotBefore()) > MaxLeafLifetime {
		t.Fatal("leaf exceeds 24 h")
	}
	// The intermediate (pathlen 0) cannot create a further CA that verifies.
	sub := &x509.Certificate{SerialNumber: inter.cert.SerialNumber, IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign, NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour), ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	subKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	subDER, err := x509.CreateCertificate(rand.Reader, sub, inter.cert, subKey.Public(), inter.key)
	if err != nil {
		t.Fatal(err)
	}
	subCert, _ := x509.ParseCertificate(subDER)
	leaf := &x509.Certificate{SerialNumber: inter.cert.SerialNumber, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour)}
	leafDER, _ := x509.CreateCertificate(rand.Reader, leaf, subCert, agent.Public(), subKey)
	leafCert, _ := x509.ParseCertificate(leafDER)
	intermediates := x509.NewCertPool()
	intermediates.AddCert(inter.cert)
	intermediates.AddCert(subCert)
	if _, err := access.VerifyClientCertificate(leafCert, roots, intermediates, now); err == nil {
		t.Fatal("pathlen 0 intermediate created a working sub-CA")
	}
}
