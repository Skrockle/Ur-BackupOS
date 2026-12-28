package pki

// Two-tier client PKI (#105, stage 3). The offline root signs exactly one
// narrow intermediate CA whose key is generated on the appliance and never
// leaves it unencrypted. The appliance can then issue short-lived client
// leaves itself (agent renewal, stage 4) while the root key stays offline in
// the rescue bundle. The legacy single-tier profile (client-ca-v1, pathlen 0)
// keeps working unchanged.

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/privatefs"
)

const (
	rootLifetimeYears    = 10
	intermediateLifetime = 365 * 24 * time.Hour
	// MaxLeafLifetime matches the identity contract: a credential is valid
	// for at most 24 hours (access.VerifyClientCertificate, identity_credentials).
	MaxLeafLifetime = access.MaxLifetime
	rootName        = "Ur-BackupOS offline client root CA"
	intermediateCN  = "Ur-BackupOS appliance client CA"
)

// InitializeRoot creates the offline root of the two-tier profile: pathlen 1,
// so it can sign one level of intermediate CA and nothing deeper.
func InitializeRoot(destination, recipientFile string) error {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return errors.New("generate root key")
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
	template := &x509.Certificate{SerialNumber: number, Subject: pkix.Name{CommonName: rootName}, NotBefore: now.Add(-time.Minute), NotAfter: now.AddDate(rootLifetimeYears, 0, 0), IsCA: true, BasicConstraintsValid: true, MaxPathLen: 1, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign}
	der, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	if err != nil {
		return errors.New("create root certificate")
	}
	return privatefs.CreateBundle(destination, "client-root-v1", map[string][]byte{"ca.pem": encode("CERTIFICATE", der), "ca-key.age": encrypted})
}

func validRoot(cert *x509.Certificate, now time.Time) bool {
	return cert.IsCA && cert.BasicConstraintsValid && !cert.MaxPathLenZero && cert.MaxPathLen == 1 && cert.KeyUsage == x509.KeyUsageCertSign|x509.KeyUsageCRLSign && len(cert.ExtKeyUsage) == 0 && len(cert.UnknownExtKeyUsage) == 0 && len(cert.UnhandledCriticalExtensions) == 0 && !now.Before(cert.NotBefore) && now.Before(cert.NotAfter) && access.AllowedPublicKey(cert.PublicKey) && cert.CheckSignatureFrom(cert) == nil && bytes.Equal(cert.RawSubject, cert.RawIssuer)
}

func validIntermediate(cert *x509.Certificate, now time.Time) bool {
	return cert.IsCA && cert.BasicConstraintsValid && cert.MaxPathLenZero && cert.MaxPathLen == 0 && cert.KeyUsage == x509.KeyUsageCertSign && len(cert.ExtKeyUsage) == 1 && cert.ExtKeyUsage[0] == x509.ExtKeyUsageClientAuth && len(cert.UnknownExtKeyUsage) == 0 && len(cert.UnhandledCriticalExtensions) == 0 && !now.Before(cert.NotBefore) && now.Before(cert.NotAfter) && cert.NotAfter.Sub(cert.NotBefore) <= intermediateLifetime+time.Hour && access.AllowedPublicKey(cert.PublicKey) && !bytes.Equal(cert.RawSubject, cert.RawIssuer)
}

func loadRoot(directory, identityFile string, now time.Time) (*x509.Certificate, crypto.Signer, error) {
	reject := errors.New("root certificate or key rejected")
	files, err := privatefs.ReadBundle(directory, "client-root-v1", []string{"ca.pem", "ca-key.age"})
	if err != nil {
		return nil, nil, err
	}
	der, err := decode(files["ca.pem"], "CERTIFICATE")
	if err != nil {
		return nil, nil, reject
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil || !validRoot(cert, now) {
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

// CreateIntermediateRequest runs on the appliance: it generates the
// intermediate key, encrypts it to the appliance's own age recipient and
// writes a CSR for the offline root.
func CreateIntermediateRequest(destination, recipientFile string) error {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return errors.New("generate intermediate key")
	}
	encrypted, err := encryptedKey(key, recipientFile)
	if err != nil {
		return err
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: intermediateCN}}, key)
	if err != nil {
		return errors.New("create intermediate request")
	}
	return privatefs.CreateBundle(destination, "client-intermediate-request-v1", map[string][]byte{"request.pem": encode("CERTIFICATE REQUEST", der), "intermediate-key.age": encrypted})
}

// IssueIntermediate runs offline with the root key. The intermediate may
// only sign client-auth leaves (EKU clientAuth, pathlen 0) for one year at
// most. Names and extensions of the request are never copied.
func IssueIntermediate(rootDirectory, identityFile, requestFile, destination string) error {
	return issueIntermediate(rootDirectory, identityFile, requestFile, destination, time.Now().UTC())
}

func issueIntermediate(rootDirectory, identityFile, requestFile, destination string, now time.Time) error {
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
	root, key, err := loadRoot(rootDirectory, identityFile, now)
	if err != nil {
		return err
	}
	number, err := serial()
	if err != nil {
		return err
	}
	notBefore := now.Add(-time.Minute)
	if root.NotBefore.After(notBefore) {
		notBefore = root.NotBefore
	}
	expires := now.Add(intermediateLifetime)
	if root.NotAfter.Before(expires) {
		expires = root.NotAfter
	}
	template := &x509.Certificate{SerialNumber: number, Subject: pkix.Name{CommonName: intermediateCN}, NotBefore: notBefore, NotAfter: expires, IsCA: true, BasicConstraintsValid: true, MaxPathLenZero: true, KeyUsage: x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	signed, err := x509.CreateCertificate(rand.Reader, template, root, request.PublicKey, key)
	if err != nil {
		return errors.New("issue intermediate certificate")
	}
	cert, err := x509.ParseCertificate(signed)
	if err != nil || !validIntermediate(cert, now) || cert.CheckSignatureFrom(root) != nil {
		return errors.New("issued intermediate verification failed")
	}
	return privatefs.CreateBundle(destination, "client-intermediate-v1", map[string][]byte{"intermediate.pem": encode("CERTIFICATE", signed)})
}

// Intermediate is the loaded appliance issuer. It holds the decrypted key in
// memory only and signs nothing but client-auth leaves.
type Intermediate struct {
	cert  *x509.Certificate
	key   crypto.Signer
	chain []byte // PEM of the intermediate, appended to every issued leaf
}

// NotAfter reports when the intermediate itself expires.
func (i *Intermediate) NotAfter() time.Time { return i.cert.NotAfter }

// LoadIntermediate verifies the intermediate against the configured client
// roots, its strict profile and that the encrypted key belongs to it.
func LoadIntermediate(requestDirectory, identityFile, certificateFile string, roots *x509.CertPool, now time.Time) (*Intermediate, error) {
	reject := errors.New("intermediate certificate or key rejected")
	if roots == nil {
		return nil, reject
	}
	files, err := privatefs.ReadBundle(requestDirectory, "client-intermediate-request-v1", []string{"request.pem", "intermediate-key.age"})
	if err != nil {
		return nil, err
	}
	data, err := privatefs.ReadPrivate(certificateFile, 16<<10)
	if err != nil {
		return nil, err
	}
	der, err := decode(data, "CERTIFICATE")
	if err != nil {
		return nil, reject
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil || !validIntermediate(cert, now) {
		return nil, reject
	}
	chains, err := cert.Verify(x509.VerifyOptions{Roots: roots, CurrentTime: now, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}})
	if err != nil || len(chains) == 0 {
		return nil, reject
	}
	for _, chain := range chains {
		if len(chain) != 2 || !validRoot(chain[1], now) {
			return nil, reject
		}
	}
	key, err := parseKey(files["intermediate-key.age"], identityFile)
	if err != nil {
		return nil, err
	}
	if !sameKey(cert.PublicKey, key.Public()) {
		return nil, reject
	}
	return &Intermediate{cert: cert, key: key, chain: encode("CERTIFICATE", cert.Raw)}, nil
}

// IssueClient signs a client-auth leaf for an already verified public key and
// returns leaf plus intermediate as PEM. The lifetime is capped by
// MaxLeafLifetime and the intermediate's own expiry. Callers own the identity
// decision; this function only signs.
func (i *Intermediate) IssueClient(public crypto.PublicKey, lifetime time.Duration, now time.Time) ([]byte, error) {
	return i.issue(public, lifetime, MaxLeafLifetime, now)
}

// IssueAgent signs the leaf of a computer. The caller has established from the
// state, not from the request, that the identity is one.
func (i *Intermediate) IssueAgent(public crypto.PublicKey, now time.Time) ([]byte, error) {
	return i.issue(public, access.MaxAgentLifetime, access.MaxAgentLifetime, now)
}

func (i *Intermediate) issue(public crypto.PublicKey, lifetime, longest time.Duration, now time.Time) ([]byte, error) {
	if i == nil || !access.AllowedPublicKey(public) || lifetime <= 0 || lifetime > longest || !now.Before(i.cert.NotAfter) {
		return nil, errors.New("client issuance rejected")
	}
	number, err := serial()
	if err != nil {
		return nil, err
	}
	notBefore := now.Add(-30 * time.Second)
	if i.cert.NotBefore.After(notBefore) {
		notBefore = i.cert.NotBefore
	}
	expires := now.Add(lifetime)
	if i.cert.NotAfter.Before(expires) {
		expires = i.cert.NotAfter
	}
	// Leaves stay inside the identity contract including the backdating.
	if expires.Sub(notBefore) > longest {
		notBefore = expires.Add(-longest)
	}
	template := &x509.Certificate{SerialNumber: number, Subject: pkix.Name{CommonName: "Ur-BackupOS client"}, NotBefore: notBefore, NotAfter: expires, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	signed, err := x509.CreateCertificate(rand.Reader, template, i.cert, public, i.key)
	if err != nil {
		return nil, errors.New("issue client certificate")
	}
	return append(encode("CERTIFICATE", signed), i.chain...), nil
}
