package pki

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"net"
	"net/netip"
	"regexp"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/privatefs"
)

const (
	serverCAKind         = "server-ca-v1"
	serverCAName         = "Ur-BackupOS appliance server CA"
	serverCALifetime     = 10 // years
	serverCAFile         = "ca.pem"
	serverCAKeyFile      = "ca-key.pem"
	ServerLeafLifetime   = 2 * 365 * 24 * time.Hour
	serverLeafCommonName = "Ur-BackupOS appliance"
)

// localName is a name that nobody can register: without a dot or under .local.
var localName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.local)?$`)

// The server CA vouches for private and loopback addresses only, so its key
// is worthless for any public address.
func serverRanges() []*net.IPNet {
	var out []*net.IPNet
	for _, cidr := range []string{"10.0.0.0/8", "127.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16"} {
		_, network, err := net.ParseCIDR(cidr)
		if err != nil {
			panic(err)
		}
		out = append(out, network)
	}
	return out
}

// InitializeServerCA creates the CA of the appliance's own server certificate.
// It is separate from the client CA and signs server leaves only: agents trust
// it instead of one certificate, so a new address does not cut them off. Its
// key lies next to the server key, in a private bundle of the service user:
// whoever takes over the server could impersonate it before, too.
func InitializeServerCA(destination string, now time.Time) error {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return errors.New("generate server CA key")
	}
	number, err := serial()
	if err != nil {
		return err
	}
	template := &x509.Certificate{SerialNumber: number, Subject: pkix.Name{CommonName: serverCAName}, NotBefore: now.Add(-time.Minute), NotAfter: now.AddDate(serverCALifetime, 0, 0), IsCA: true, BasicConstraintsValid: true, MaxPathLenZero: true, KeyUsage: x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, PermittedDNSDomainsCritical: true, PermittedIPRanges: serverRanges()}
	der, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	if err != nil {
		return errors.New("create server CA certificate")
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return errors.New("encode server CA key")
	}
	defer clear(keyDER)
	return privatefs.CreateBundle(destination, serverCAKind, map[string][]byte{serverCAFile: encode("CERTIFICATE", der), serverCAKeyFile: encode("PRIVATE KEY", keyDER)})
}

func validServerCA(cert *x509.Certificate, now time.Time) bool {
	return cert.IsCA && cert.BasicConstraintsValid && cert.MaxPathLenZero && cert.MaxPathLen == 0 && cert.KeyUsage == x509.KeyUsageCertSign && len(cert.ExtKeyUsage) == 1 && cert.ExtKeyUsage[0] == x509.ExtKeyUsageServerAuth && len(cert.UnknownExtKeyUsage) == 0 && len(cert.UnhandledCriticalExtensions) == 0 && len(cert.PermittedIPRanges) != 0 && !now.Before(cert.NotBefore) && now.Before(cert.NotAfter) && access.AllowedPublicKey(cert.PublicKey) && bytes.Equal(cert.RawSubject, cert.RawIssuer) && cert.CheckSignature(cert.SignatureAlgorithm, cert.RawTBSCertificate, cert.Signature) == nil
}

func loadServerCA(directory string, now time.Time) (*x509.Certificate, crypto.Signer, error) {
	files, err := privatefs.ReadBundle(directory, serverCAKind, []string{serverCAFile, serverCAKeyFile})
	if err != nil {
		return nil, nil, errors.New("server CA unavailable")
	}
	defer clear(files[serverCAKeyFile])
	der, err := decode(files[serverCAFile], "CERTIFICATE")
	if err != nil {
		return nil, nil, err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil || !validServerCA(cert, now) {
		return nil, nil, errors.New("server CA certificate rejected")
	}
	keyDER, err := decode(files[serverCAKeyFile], "PRIVATE KEY")
	if err != nil {
		return nil, nil, err
	}
	defer clear(keyDER)
	parsed, err := x509.ParsePKCS8PrivateKey(keyDER)
	if err != nil {
		return nil, nil, errors.New("server CA key rejected")
	}
	key, ok := parsed.(crypto.Signer)
	if !ok {
		return nil, nil, errors.New("server CA key rejected")
	}
	got, err1 := x509.MarshalPKIXPublicKey(key.Public())
	want, err2 := x509.MarshalPKIXPublicKey(cert.PublicKey)
	if err1 != nil || err2 != nil || !bytes.Equal(got, want) {
		return nil, nil, errors.New("server CA key does not match")
	}
	return cert, key, nil
}

// IssueServer signs a new server certificate with a new key for exactly one
// address and the local names of the appliance, and returns both as PEM.
func IssueServer(directory string, ip netip.Addr, names []string, now time.Time) (certPEM, keyPEM []byte, err error) {
	if !ip.Is4() || !(ip.IsPrivate() || ip.IsLoopback()) {
		return nil, nil, errors.New("server certificate requires a private or loopback IPv4 address")
	}
	for _, name := range names {
		if !localName.MatchString(name) {
			return nil, nil, errors.New("server certificate requires local names")
		}
	}
	ca, caKey, err := loadServerCA(directory, now)
	if err != nil {
		return nil, nil, err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, errors.New("generate server key")
	}
	number, err := serial()
	if err != nil {
		return nil, nil, err
	}
	notBefore, expires := now.Add(-time.Minute), now.Add(ServerLeafLifetime)
	if ca.NotBefore.After(notBefore) {
		notBefore = ca.NotBefore
	}
	if ca.NotAfter.Before(expires) {
		expires = ca.NotAfter
	}
	template := &x509.Certificate{SerialNumber: number, Subject: pkix.Name{CommonName: serverLeafCommonName}, NotBefore: notBefore, NotAfter: expires, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, IPAddresses: []net.IP{ip.AsSlice()}, DNSNames: names}
	der, err := x509.CreateCertificate(rand.Reader, template, ca, key.Public(), caKey)
	if err != nil {
		return nil, nil, errors.New("issue server certificate")
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, nil, errors.New("issued server certificate rejected")
	}
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	if _, err = leaf.Verify(x509.VerifyOptions{Roots: roots, DNSName: ip.String(), CurrentTime: now}); err != nil {
		return nil, nil, errors.New("issued server certificate rejected")
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, nil, errors.New("encode server key")
	}
	defer clear(keyDER)
	return encode("CERTIFICATE", der), encode("PRIVATE KEY", keyDER), nil
}
