//go:build linux && amd64

package nativelab

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The REST backend qualification: the pinned rest-server with server-side TLS
// and the append-only profile. The client backs up over the network, restores,
// and can never delete — the server rejects every delete operation.
func TestNativeRestServerAppendOnly(t *testing.T) {
	serverBin := os.Getenv("URBACKUPOS_NATIVE_REST_SERVER_BIN")
	resticBin := os.Getenv("URBACKUPOS_NATIVE_RESTIC_BIN")
	serverSum := os.Getenv("URBACKUPOS_NATIVE_REST_SERVER_SHA256")
	if serverBin == "" || resticBin == "" {
		t.Skip("explicit native rest-server opt-in required")
	}
	if serverSum != "" {
		raw, e := os.ReadFile(serverBin)
		if e != nil {
			t.Fatal(e)
		}
		sum := sha256.Sum256(raw)
		if hex.EncodeToString(sum[:]) != serverSum {
			t.Fatalf("rest-server binary digest mismatch: %s", hex.EncodeToString(sum[:]))
		}
	}
	root := t.TempDir()
	datadir := filepath.Join(root, "data")
	if e := os.Mkdir(datadir, 0o700); e != nil {
		t.Fatal(e)
	}

	// The synthetic TLS material: a local CA and a server certificate for
	// 127.0.0.1, both valid for this test run only.
	caKey, e := rsa.GenerateKey(rand.Reader, 2048)
	if e != nil {
		t.Fatal(e)
	}
	caTmpl := x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "ubos lab ca"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, KeyUsage: x509.KeyUsageCertSign, BasicConstraintsValid: true}
	caDER, e := x509.CreateCertificate(rand.Reader, &caTmpl, &caTmpl, &caKey.PublicKey, caKey)
	if e != nil {
		t.Fatal(e)
	}
	caCert, e := x509.ParseCertificate(caDER)
	if e != nil {
		t.Fatal(e)
	}
	serverKey, e := rsa.GenerateKey(rand.Reader, 2048)
	if e != nil {
		t.Fatal(e)
	}
	serverTmpl := x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "127.0.0.1"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	serverDER, e := x509.CreateCertificate(rand.Reader, &serverTmpl, caCert, &serverKey.PublicKey, caKey)
	if e != nil {
		t.Fatal(e)
	}
	caPath := filepath.Join(root, "ca.pem")
	writePEM := func(path, kind string, der []byte) {
		if e := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: der}), 0o600); e != nil {
			t.Fatal(e)
		}
	}
	writePEM(caPath, "CERTIFICATE", caDER)
	serverCertPath := filepath.Join(root, "server.pem")
	writePEM(serverCertPath, "CERTIFICATE", serverDER)
	serverKeyPath := filepath.Join(root, "server.key")
	if e := os.WriteFile(serverKeyPath, pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(serverKey)}), 0o600); e != nil {
		t.Fatal(e)
	}

	// The pinned rest-server with the append-only profile, bound to localhost.
	listen := "127.0.0.1:18432"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cmd := exec.CommandContext(ctx, serverBin, "--append-only", "--tls", "--tls-cert", serverCertPath, "--tls-key", serverKeyPath, "--path", datadir, "--listen", listen, "--no-auth")
	cmd.Dir = root
	if e := cmd.Start(); e != nil {
		t.Fatal(e)
	}
	defer func() {
		cancel()
		_ = cmd.Wait()
	}()
	// Wait for the TLS listener.
	ready := false
	for i := 0; i < 100 && !ready; i++ {
		conn, e := net.DialTimeout("tcp", listen, 100*time.Millisecond)
		if e == nil {
			conn.Close()
			ready = true
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !ready {
		t.Fatal("rest-server did not become ready")
	}
	url := "rest:https://" + listen + "/"

	restic := func(args ...string) (string, error) {
		full := append([]string{"-r", url, "--cacert", caPath, "--password-command", "echo labpw", "--json", "--no-cache"}, args...)
		c := exec.Command(resticBin, full...)
		c.Dir = root
		out, err := c.CombinedOutput()
		return string(out), err
	}
	src := filepath.Join(root, "src")
	if e := os.Mkdir(src, 0o700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(src, "file.txt"), []byte("synthetic rest payload"), 0o600); e != nil {
		t.Fatal(e)
	}

	if out, e := restic("init"); e != nil {
		t.Fatal("init over REST failed:", out, e)
	}
	if out, e := restic("backup", "src"); e != nil {
		t.Fatal("backup over REST failed:", out, e)
	}
	snaps, e := restic("snapshots")
	if e != nil || !strings.Contains(snaps, "\"short_id\"") {
		t.Fatal("snapshots over REST wrong:", snaps, e)
	}
	dst := filepath.Join(root, "dst")
	if out, e := restic("restore", "latest", "--target", dst); e != nil {
		t.Fatal("restore over REST failed:", out, e)
	}
	if raw, e := os.ReadFile(filepath.Join(dst, "src", "file.txt")); e != nil || string(raw) != "synthetic rest payload" {
		t.Fatal("restored content wrong:", raw, e)
	}
	// The append-only profile: the client's delete is rejected server-side and
	// the snapshot survives.
	id := strings.TrimSpace(snapshotID(t, restic))
	if out, e := restic("forget", id); e == nil {
		t.Fatal("forget over append-only REST succeeded — SEC-003 violated:", out)
	}
	snaps, e = restic("snapshots")
	if e != nil || !strings.Contains(snaps, id) {
		t.Fatal("snapshot did not survive the rejected delete:", snaps, e)
	}
	fmt.Fprintln(os.Stderr, "REST qualification: backup, restore and append-only negative passed")
}

// snapshotID returns the first full snapshot id from the restic snapshots JSON.
func snapshotID(t *testing.T, restic func(...string) (string, error)) string {
	t.Helper()
	out, e := restic("snapshots")
	if e != nil {
		t.Fatal(e)
	}
	start := strings.Index(out, "\"id\":\"")
	if start < 0 {
		t.Fatal("snapshot id missing:", out)
	}
	start += len("\"id\":\"")
	end := strings.Index(out[start:], "\"")
	if end < 0 {
		t.Fatal("snapshot id unterminated")
	}
	return out[start : start+end]
}
