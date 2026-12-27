package pki

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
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

func TestAgentCertificateLifetime(t *testing.T) {
	now := time.Now().UTC()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	root, rootKey := testRoot(t, now)
	roots := x509.NewCertPool()
	roots.AddCert(root)
	issuer := func(end time.Time) *Intermediate { return testIssuer(t, root, rootKey, now, end) }
	first, second := issuer(now.Add(300*24*time.Hour)), issuer(now.Add(365*24*time.Hour))
	chain, err := first.IssueAgent(key.Public(), now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = access.VerifyClientPEM(chain, roots, now); err == nil {
		t.Fatal("30 days accepted outside of the way for computers")
	}
	cert, err := access.VerifyAgentPEM(chain, roots, now)
	if err != nil {
		t.Fatal(err)
	}
	if left := cert.NotAfter().Sub(now); left > access.MaxAgentLifetime || left < 29*24*time.Hour {
		t.Fatal("lifetime", left)
	}
	if !cert.Fits(access.Agent) || cert.Fits(access.Administrator) || cert.Fits(access.BackupOperator) || cert.Fits(access.Auditor) {
		t.Fatal("long certificate fits a wrong role")
	}
	// The issuer was replaced while the computer was off. Its certificate brings
	// the old issuer along and stays valid to its own end.
	if _, err = access.VerifyAgentPEM(chain, roots, now.Add(29*24*time.Hour)); err != nil {
		t.Fatal("computer locked out by a new issuer", err)
	}
	if next, err := second.IssueAgent(key.Public(), now.Add(29*24*time.Hour)); err != nil {
		t.Fatal(err)
	} else if _, err = access.VerifyAgentPEM(next, roots, now.Add(29*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	// Never beyond the end of the issuer, and nothing after it.
	end := now.Add(10 * 24 * time.Hour)
	short := issuer(end)
	if chain, err = short.IssueAgent(key.Public(), now); err != nil {
		t.Fatal(err)
	}
	if cert, err = access.VerifyAgentPEM(chain, roots, now); err != nil || cert.NotAfter().After(end) {
		t.Fatal("outlives its issuer", cert.NotAfter(), err)
	}
	if _, err = short.IssueAgent(key.Public(), end); err == nil {
		t.Fatal("expired issuer signs")
	}
}

func testRoot(t *testing.T, now time.Time) (*x509.Certificate, *ecdsa.PrivateKey) {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: rootName}, NotBefore: now.Add(-time.Minute), NotAfter: now.AddDate(rootLifetimeYears, 0, 0), IsCA: true, BasicConstraintsValid: true, MaxPathLen: 1, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign}
	der, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return cert, key
}

func testIssuer(t *testing.T, root *x509.Certificate, rootKey *ecdsa.PrivateKey, now, end time.Time) *Intermediate {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	number, err := serial()
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: number, Subject: pkix.Name{CommonName: intermediateCN}, NotBefore: now.Add(-time.Minute), NotAfter: end, IsCA: true, BasicConstraintsValid: true, MaxPathLenZero: true, KeyUsage: x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	der, err := x509.CreateCertificate(rand.Reader, template, root, key.Public(), rootKey)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return &Intermediate{cert: cert, key: key, chain: encode("CERTIFICATE", cert.Raw)}
}
