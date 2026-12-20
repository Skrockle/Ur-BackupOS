package storageprov

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// RustFS service material (docs/architecture/2026-12-20-pool-create-rustfs.md).
// InitRustFS creates, once, in an empty private directory owned by root:
//
//	credentials.env      RUSTFS_ACCESS_KEY / RUSTFS_SECRET_KEY (maintenance identity)
//	maintenance.key      the same two values, one per line, for local admin tools
//	tls/ca.pem, tls/rustfs_cert.pem, tls/rustfs_key.pem   loopback TLS (127.0.0.1, localhost)
//	.complete            written last
//
// and publishes the CA certificate to caOut (0644) for S3 clients on the
// appliance. A complete directory is left alone; a partial one is refused
// and never cleaned up automatically.
const (
	rustfsComplete = ".complete"
	rustfsLifetime = 10 * 365 * 24 * time.Hour
)

func InitRustFS(dir, caOut string, now time.Time) (created bool, err error) {
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || !filepath.IsAbs(caOut) || filepath.Clean(caOut) != caOut {
		return false, errors.New("paths must be clean and absolute")
	}
	if _, err := os.Lstat(filepath.Join(dir, rustfsComplete)); err == nil {
		return false, nil
	}
	if err := os.Mkdir(dir, 0o700); err != nil && !os.IsExist(err) {
		return false, errors.New("cannot create the RustFS directory")
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
		return false, errors.New("RustFS directory must be a private directory")
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		return false, errors.New("RustFS directory holds an incomplete earlier setup; check and empty it by hand")
	}
	access, err := randomHex(10)
	if err != nil {
		return false, err
	}
	secret, err := randomHex(20)
	if err != nil {
		return false, err
	}
	access = "ubosadmin" + access
	caPEM, certPEM, keyPEM, err := loopbackTLS(now)
	if err != nil {
		return false, err
	}
	write := func(name string, data []byte, mode os.FileMode) error {
		f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
		if err != nil {
			return errors.New("cannot create " + filepath.Base(name))
		}
		_, werr := f.Write(data)
		serr := f.Sync()
		if cerr := f.Close(); werr != nil || serr != nil || cerr != nil {
			return errors.New("cannot write " + filepath.Base(name))
		}
		return nil
	}
	tls := filepath.Join(dir, "tls")
	if err := os.Mkdir(tls, 0o700); err != nil {
		return false, errors.New("cannot create the TLS directory")
	}
	for _, f := range []struct {
		name string
		data []byte
	}{
		{filepath.Join(dir, "credentials.env"), []byte("RUSTFS_ACCESS_KEY=" + access + "\nRUSTFS_SECRET_KEY=" + secret + "\n")},
		{filepath.Join(dir, "maintenance.key"), []byte(access + "\n" + secret + "\n")},
		{filepath.Join(tls, "ca.pem"), caPEM},
		{filepath.Join(tls, "rustfs_cert.pem"), certPEM},
		{filepath.Join(tls, "rustfs_key.pem"), keyPEM},
	} {
		if err := write(f.name, f.data, 0o600); err != nil {
			return false, err
		}
	}
	if err := syncDir(tls); err != nil {
		return false, errors.New("cannot sync the TLS directory")
	}
	// The public CA copy is replaced atomically; it carries no secret.
	tmp := caOut + ".new"
	_ = os.Remove(tmp)
	if err := write(tmp, caPEM, 0o644); err != nil {
		return false, err
	}
	if err := os.Chmod(tmp, 0o644); err != nil || os.Rename(tmp, caOut) != nil {
		return false, errors.New("cannot publish the CA certificate")
	}
	if err := write(filepath.Join(dir, rustfsComplete), []byte("rustfs-service-v1\n"), 0o600); err != nil {
		return false, err
	}
	return true, syncDir(dir)
}

func randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", errors.New("no randomness")
	}
	return hex.EncodeToString(b), nil
}

// loopbackTLS makes a CA whose key is discarded right away and one server
// certificate for 127.0.0.1 and localhost. Re-issuing means a new directory.
func loopbackTLS(now time.Time) (caPEM, certPEM, keyPEM []byte, err error) {
	serial := func() (*big.Int, error) { return rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127)) }
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, nil, errors.New("generate CA key")
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, nil, errors.New("generate server key")
	}
	caSerial, err := serial()
	if err != nil {
		return nil, nil, nil, err
	}
	leafSerial, err := serial()
	if err != nil {
		return nil, nil, nil, err
	}
	ca := &x509.Certificate{SerialNumber: caSerial, Subject: pkix.Name{CommonName: "Ur-BackupOS storage engine CA"}, NotBefore: now.Add(-time.Minute), NotAfter: now.Add(rustfsLifetime), IsCA: true, BasicConstraintsValid: true, MaxPathLenZero: true, KeyUsage: x509.KeyUsageCertSign}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, caKey.Public(), caKey)
	if err != nil {
		return nil, nil, nil, errors.New("create CA certificate")
	}
	caCert, err := x509.ParseCertificate(caDER)
	if err != nil {
		return nil, nil, nil, err
	}
	leaf := &x509.Certificate{SerialNumber: leafSerial, Subject: pkix.Name{CommonName: "localhost"}, NotBefore: now.Add(-time.Minute), NotAfter: now.Add(rustfsLifetime), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, BasicConstraintsValid: true, DNSNames: []string{"localhost"}, IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}}
	leafDER, err := x509.CreateCertificate(rand.Reader, leaf, caCert, key.Public(), caKey)
	if err != nil {
		return nil, nil, nil, errors.New("create server certificate")
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, nil, nil, errors.New("encode server key")
	}
	enc := func(kind string, der []byte) []byte { return pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: der}) }
	return enc("CERTIFICATE", caDER), enc("CERTIFICATE", leafDER), enc("PRIVATE KEY", keyDER), nil
}

// RustFSCredentials reads the maintenance identity of a complete RustFS
// directory for the service start. systemd itself must not read the files
// (EnvironmentFile): under SELinux, init_t may not read var_t on the services
// partition, and a silently skipped file would start RustFS with its built-in
// default credentials. A missing or malformed file is an error, never a default.
func RustFSCredentials(dir string) (access, secret string, err error) {
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir {
		return "", "", errors.New("path must be clean and absolute")
	}
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
		return "", "", errors.New("RustFS directory must be a private directory")
	}
	if _, err := os.Lstat(filepath.Join(dir, rustfsComplete)); err != nil {
		return "", "", errors.New("RustFS directory is not complete")
	}
	keyFile := filepath.Join(dir, "maintenance.key")
	if info, err := os.Lstat(keyFile); err != nil || !info.Mode().IsRegular() {
		return "", "", errors.New("maintenance key must be a private regular file")
	}
	f, err := os.Open(keyFile)
	if err != nil {
		return "", "", errors.New("maintenance key unreadable")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 || info.Size() > 512 {
		return "", "", errors.New("maintenance key must be a private regular file")
	}
	buf := make([]byte, 513)
	n, _ := f.Read(buf)
	lines := strings.Split(string(buf[:n]), "\n")
	if len(lines) != 3 || lines[2] != "" || !validRustFSKey(lines[0], 3, 128) || !validRustFSKey(lines[1], 8, 128) {
		return "", "", errors.New("maintenance key is malformed")
	}
	return lines[0], lines[1], nil
}

func validRustFSKey(s string, min, max int) bool {
	if len(s) < min || len(s) > max {
		return false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}
