//go:build linux && amd64

package nativelab

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/restgateway"
)

const restServerDigest = "a6f15013b142666ca3d046b8d862b00a9651c3683900a54654633a56ecca6aff"

type networkCertificate struct {
	certificate tls.Certificate
	parsed      *x509.Certificate
	key         *ecdsa.PrivateKey
	pem         []byte
}

func issueNetworkCertificate(t *testing.T, ca *networkCertificate, serial int64, server bool) networkCertificate {
	t.Helper()
	key, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	now := time.Now()
	template := &x509.Certificate{SerialNumber: big.NewInt(serial), NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour), BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature}
	parent := template
	signer := key
	if ca == nil {
		template.IsCA = true
		template.KeyUsage |= x509.KeyUsageCertSign
	} else {
		parent = ca.parsed
		signer = ca.key
		if server {
			template.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
			template.IPAddresses = []net.IP{net.ParseIP("127.0.0.1")}
		} else {
			template.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
		}
	}
	der, e := x509.CreateCertificate(rand.Reader, template, parent, &key.PublicKey, signer)
	if e != nil {
		t.Fatal(e)
	}
	parsed, e := x509.ParseCertificate(der)
	if e != nil {
		t.Fatal(e)
	}
	public := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyDER, e := x509.MarshalPKCS8PrivateKey(key)
	if e != nil {
		t.Fatal(e)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	clear(keyDER)
	combined := append(append([]byte(nil), public...), keyPEM...)
	clear(keyPEM)
	t.Cleanup(func() { clear(combined) })
	return networkCertificate{certificate: tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, parsed: parsed, key: key, pem: combined}
}
func startNativeREST(t *testing.T, l nativeLab, root string) (string, func()) {
	t.Helper()
	bin := os.Getenv("URBACKUPOS_NATIVE_REST_SERVER_BIN")
	if bin == "" {
		t.Skip("explicit native rest-server binary opt-in required")
	}
	file, e := privatefs.OpenPrivate(bin, 64<<20)
	if e != nil {
		t.Fatal("private native server binary required")
	}
	defer file.Close()
	digest := sha256.New()
	io.Copy(digest, file)
	if hex.EncodeToString(digest.Sum(nil)) != restServerDigest {
		t.Fatal("native server binary digest rejected")
	}
	if _, e = file.Seek(0, io.SeekStart); e != nil {
		t.Fatal(e)
	}
	socket := filepath.Join(l.root, "native.sock")
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, "/proc/self/fd/3", "--path", root, "--listen", "unix:"+socket, "--proxy-auth-username", restgateway.NativeIdentityHeader, "--private-repos", "--append-only", "--max-size", "20971520")
	cmd.ExtraFiles = []*os.File{file}
	cmd.Dir = l.root
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + l.root, "TMPDIR=" + filepath.Join(l.root, "tmp"), "GOMAXPROCS=2"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		e := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if e == syscall.ESRCH {
			return os.ErrProcessDone
		}
		return e
	}
	cmd.WaitDelay = 3 * time.Second
	out := &cappedOutput{}
	cmd.Stdout = out
	cmd.Stderr = out
	if e = cmd.Start(); e != nil {
		cancel()
		t.Fatal("native server failed to start")
	}
	done := make(chan struct{})
	go func() { cmd.Wait(); close(done) }()
	stop := func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("native server did not stop")
		}
		if syscall.Kill(-cmd.Process.Pid, 0) != syscall.ESRCH {
			t.Error("native server group still active")
		}
	}
	t.Cleanup(stop)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		info, e := os.Lstat(socket)
		if e == nil && info.Mode()&os.ModeSocket != 0 {
			if e = os.Chmod(socket, 0o600); e != nil {
				t.Fatal(e)
			}
			return socket, stop
		}
		select {
		case <-done:
			t.Fatal("native server exited before socket creation")
		default:
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("native server socket did not appear")
	return "", stop
}
func runNetworkRestic(t *testing.T, l nativeLab, caFile string, certificate networkCertificate, args ...string) []byte {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	options := []string{"--cacert", caFile, "--tls-client-cert", "/proc/self/fd/4"}
	options = append(options, args...)
	c, e := l.command(ctx, options...)
	if e != nil {
		t.Fatal(e)
	}
	defer c.reader.Close()
	reader, writer, e := os.Pipe()
	if e != nil {
		t.Fatal(e)
	}
	defer reader.Close()
	if _, e = writer.Write(certificate.pem); e != nil {
		writer.Close()
		t.Fatal(e)
	}
	writer.Close()
	c.cmd.ExtraFiles = append(c.cmd.ExtraFiles, reader)
	if e = c.cmd.Run(); e != nil {
		t.Fatal("native TLS operation failed (output withheld)")
	}
	if bytes.Contains(c.out.Bytes(), bytes.TrimSpace(l.password)) || bytes.Contains(c.stderr.Bytes(), bytes.TrimSpace(l.password)) {
		t.Fatal("secret in native transport output")
	}
	return append([]byte(nil), c.out.Bytes()...)
}
func TestNativeRESTGatewayUsesMTLSAndAppendOnlyIsolation(t *testing.T) {
	l := newLab(t)
	if os.Getenv("URBACKUPOS_NATIVE_REST_SERVER_BIN") == "" {
		t.Skip("explicit native rest-server opt-in required")
	}
	nativeRoot := filepath.Join(l.root, "native-root")
	parent := filepath.Join(nativeRoot, "s-source")
	if e := os.MkdirAll(parent, 0o700); e != nil {
		t.Fatal(e)
	}
	l.repo = filepath.Join(parent, "r-repo")
	l.run(t, 0, "init", "--repository-version", "2")
	generateDataset(t, filepath.Join(l.root, "source"))
	original, e := manifest(filepath.Join(l.root, "source"))
	if e != nil {
		t.Fatal(e)
	}
	socket, stopNative := startNativeREST(t, l, nativeRoot)
	gateway, e := restgateway.New(socket, []restgateway.Binding{{SourceID: "source", RepositoryID: "repo"}})
	if e != nil {
		t.Fatal(e)
	}
	defer gateway.Close()
	ca := issueNetworkCertificate(t, nil, 100, false)
	serverCertificate := issueNetworkCertificate(t, &ca, 101, true)
	clientCertificate := issueNetworkCertificate(t, &ca, 102, false)
	foreignCertificate := issueNetworkCertificate(t, &ca, 103, false)
	roots := x509.NewCertPool()
	roots.AddCert(ca.parsed)
	approved, e := access.VerifyClientCertificate(clientCertificate.parsed, roots, nil, time.Now())
	if e != nil {
		t.Fatal(e)
	}
	principal := access.Principal{ID: "agent", Role: access.Agent, SourceIDs: []string{"source"}, RepositoryIDs: []string{"repo"}}
	var revoked atomic.Bool
	// Isolated HTTPS fixture uses the shared signed certificate profile and scope
	// owner. This is not yet the productive server's durable identity registration.
	front := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 {
			http.Error(w, "certificate required", 403)
			return
		}
		verified, e := access.VerifyClientCertificate(r.TLS.PeerCertificates[0], roots, nil, time.Now())
		if e != nil || verified.Fingerprint() != approved.Fingerprint() || revoked.Load() {
			http.Error(w, "identity unavailable", 403)
			return
		}
		gateway.ServeAgent(w, r, principal)
	}))
	front.Config.ErrorLog = log.New(io.Discard, "", 0)
	front.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{serverCertificate.certificate}, ClientCAs: roots, ClientAuth: tls.RequireAndVerifyClientCert, SessionTicketsDisabled: true}
	front.StartTLS()
	defer front.Close()
	caFile := filepath.Join(l.root, "public-ca.pem")
	if e = os.WriteFile(caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ca.parsed.Raw}), 0o600); e != nil {
		t.Fatal(e)
	}
	remote := l
	remote.repo = "rest:" + front.URL + restgateway.Prefix + "repo/"
	data := runNetworkRestic(t, remote, caFile, clientCertificate, "backup", "--host", "source", "--", filepath.Join(l.root, "source"))
	summary, e := parseSummary(data)
	if e != nil {
		t.Fatal("network backup summary rejected")
	}
	// Remove the original pathname, then restore exclusively through the mTLS REST path.
	if e = os.Rename(filepath.Join(l.root, "source"), filepath.Join(l.root, "source-hidden")); e != nil {
		t.Fatal(e)
	}
	restore := filepath.Join(l.root, "network-restore")
	runNetworkRestic(t, remote, caFile, clientCertificate, "restore", summary.SnapshotID+":"+filepath.Join(l.root, "source"), "--target", restore, "--verify", "--overwrite", "never")
	got, e := manifest(restore)
	if e != nil || !reflect.DeepEqual(original, got) {
		t.Fatal("native network restore differs", e)
	}
	transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, Certificates: []tls.Certificate{clientCertificate.certificate}, MinVersion: tls.VersionTLS13}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	request := func(method, path string, body []byte, headers map[string]string) int {
		t.Helper()
		r, e := http.NewRequest(method, front.URL+path, bytes.NewReader(body))
		if e != nil {
			t.Fatal(e)
		}
		for k, v := range headers {
			r.Header.Set(k, v)
		}
		response, e := client.Do(r)
		if e != nil {
			t.Fatal("native HTTP request failed")
		}
		io.Copy(io.Discard, response.Body)
		response.Body.Close()
		return response.StatusCode
	}
	if code := request("GET", restgateway.Prefix+"foreign/config", nil, map[string]string{restgateway.NativeIdentityHeader: "foreign"}); code != 404 {
		t.Fatal("foreign repository accessed", code)
	}
	if code := request("GET", restgateway.Prefix+"repo/config", nil, map[string]string{restgateway.NativeIdentityHeader: "foreign"}); code != 200 {
		t.Fatal("spoofed header overrode bound source", code)
	}
	for _, kind := range []string{"snapshots", "data", "keys", "index"} {
		id := summary.SnapshotID
		if code := request("DELETE", restgateway.Prefix+"repo/"+kind+"/"+id, nil, nil); code != 404 {
			t.Fatal("destructive request allowed", kind, code)
		}
	}
	// Gateway allows blob POST; rest-server independently rejects overwrite.
	snapshotBytes, e := os.ReadFile(filepath.Join(l.repo, "snapshots", summary.SnapshotID))
	if e != nil {
		t.Fatal(e)
	}
	if code := request("POST", restgateway.Prefix+"repo/snapshots/"+summary.SnapshotID, snapshotBytes, nil); code != http.StatusForbidden {
		t.Fatal("native append-only snapshot overwrite not explicitly rejected", code)
	}
	quotaBlob := bytes.Repeat([]byte("quota-test-encrypted-placeholder"), 600000)
	quotaDigest := sha256.Sum256(quotaBlob)
	if code := request("POST", restgateway.Prefix+"repo/data/"+hex.EncodeToString(quotaDigest[:]), quotaBlob, nil); code != http.StatusInsufficientStorage {
		t.Fatal("native quota did not report storage exhaustion", code)
	}
	clear(quotaBlob)
	locks, e := os.ReadDir(filepath.Join(l.repo, "locks"))
	if e != nil || len(locks) != 0 {
		t.Fatal("native lock lifecycle did not complete", e)
	}
	nativeTransport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}
	defer nativeTransport.CloseIdleConnections()
	nativeClient := &http.Client{Transport: nativeTransport, Timeout: 5 * time.Second}
	for _, probe := range []struct {
		path string
		want int
	}{
		{"/s-source/r-repo/snapshots/" + summary.SnapshotID, http.StatusForbidden},
		{"/s-foreign/r-repo/snapshots/" + summary.SnapshotID, http.StatusUnauthorized},
	} {
		req, e := http.NewRequest("DELETE", "http://native.invalid"+probe.path, nil)
		if e != nil {
			t.Fatal(e)
		}
		req.Header.Set(restgateway.NativeIdentityHeader, "s-source")
		response, e := nativeClient.Do(req)
		if e != nil {
			t.Fatal(e)
		}
		io.Copy(io.Discard, response.Body)
		response.Body.Close()
		if response.StatusCode != probe.want {
			t.Fatal("native independent private/append-only defense failed", response.StatusCode)
		}
	}
	l.run(t, 0, "check", "--read-data")
	revoked.Store(true)
	if code := request("GET", restgateway.Prefix+"repo/config", nil, nil); code != 403 {
		t.Fatal("revoked identity retained keepalive access")
	}
	for _, cert := range []*networkCertificate{nil, &foreignCertificate} {
		tlsConfig := &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS13}
		if cert != nil {
			tlsConfig.Certificates = []tls.Certificate{cert.certificate}
		}
		tr := &http.Transport{TLSClientConfig: tlsConfig}
		c := &http.Client{Transport: tr, Timeout: 5 * time.Second}
		response, e := c.Get(front.URL + restgateway.Prefix + "repo/config")
		if e == nil {
			io.Copy(io.Discard, response.Body)
			response.Body.Close()
			if response.StatusCode < 400 {
				t.Error("missing or unknown certificate accepted")
			}
		}
		tr.CloseIdleConnections()
	}
	wrongTrust := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: x509.NewCertPool(), Certificates: []tls.Certificate{clientCertificate.certificate}, MinVersion: tls.VersionTLS13}}
	wrongTrustClient := &http.Client{Transport: wrongTrust, Timeout: 5 * time.Second}
	if response, e := wrongTrustClient.Get(front.URL + restgateway.Prefix + "repo/config"); e == nil {
		response.Body.Close()
		t.Error("untrusted server certificate accepted")
	}
	wrongTrust.CloseIdleConnections()
	revoked.Store(false)
	stopNative()
	if code := request("GET", restgateway.Prefix+"repo/config", nil, nil); code != 502 && code != 503 {
		t.Fatal("dead native server produced success", code)
	}
	l.run(t, 0, "check", "--read-data")
	t.Log("native mTLS backup/restore, scoped routing, header isolation, append-only overwrite rejection, quota, per-request revocation and missing/foreign certificate checks passed")
}
