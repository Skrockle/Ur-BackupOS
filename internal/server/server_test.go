package server

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/state"
)

type certificateFixture struct {
	cert            tls.Certificate
	der             []byte
	certPEM, keyPEM []byte
}

func TestPersistentStateStartupIsExplicitAndReadOnly(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("state platform unqualified")
	}
	cfg, ca, status, _ := fixture(t)
	cfg.StateDir = filepath.Join(t.TempDir(), "state")
	if _, err := New(cfg); err == nil {
		t.Fatal("missing state initialized by server")
	}
	store, err := state.Initialize(context.Background(), cfg.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.CreateSource(context.Background(), state.Source{ID: "sensitive-source-name", Kind: "qnap"}); err != nil {
		t.Fatal(err)
	}
	for _, err := range []error{store.CreateTarget(context.Background(), state.Target{ID: "target", Kind: "local"}), store.CreatePolicy(context.Background(), state.Policy{ID: "policy", SourceID: "sensitive-source-name", TargetID: "target"}), store.Enqueue(context.Background(), state.Job{ID: "sensitive-job", PolicyID: "policy"})} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err = store.ClaimNext(context.Background(), time.Now(), 1, time.Minute); err != nil {
		t.Fatal(err)
	}
	store.Close()
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	l, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx, l) }()
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(ca.certPEM)
	transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, Certificates: []tls.Certificate{status.cert}, MinVersion: tls.VersionTLS13}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 2 * time.Second}
	res, err := client.Get("https://" + l.Addr().String() + "/api/v1/status")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || !strings.Contains(string(body), `"state_available":true`) || !strings.Contains(string(body), `"sources":1`) || strings.Contains(string(body), "sensitive-source-name") {
		t.Fatalf("unexpected state status %s", body)
	}
	if !strings.Contains(string(body), `"backup_ready":false`) {
		t.Fatal("state availability implies backup readiness")
	}
	if !strings.Contains(string(body), `"reconciling":1`) || strings.Contains(string(body), "sensitive-job") {
		t.Fatal("missing private aggregate job status", string(body))
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(6 * time.Second):
		t.Fatal("state server shutdown hangs")
	}
	store, err = state.Open(context.Background(), cfg.StateDir)
	if err != nil {
		t.Fatal("shutdown retained state lock", err)
	}
	store.Close()
}

func issue(t *testing.T, parent *certificateFixture, serial int64, usage x509.ExtKeyUsage, expired bool) certificateFixture {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(serial), Subject: pkix.Name{CommonName: fmt.Sprint("test-", serial)}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{usage}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}}
	parentCert, parentKey := tmpl, key
	if parent == nil {
		tmpl.IsCA = true
		tmpl.KeyUsage |= x509.KeyUsageCertSign
		tmpl.ExtKeyUsage = nil
	} else {
		parentCert, err = x509.ParseCertificate(parent.der)
		if err != nil {
			t.Fatal(err)
		}
		parentKey = parent.cert.PrivateKey.(*ecdsa.PrivateKey)
	}
	if expired {
		tmpl.NotAfter = time.Now().Add(-time.Minute)
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, parentCert, &key.PublicKey, parentKey)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	f := certificateFixture{der: der, certPEM: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), keyPEM: pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})}
	f.cert, err = tls.X509KeyPair(f.certPEM, f.keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func fingerprint(f certificateFixture) string {
	sum := sha256.Sum256(f.der)
	return hex.EncodeToString(sum[:])
}

func fixture(t *testing.T) (Config, certificateFixture, certificateFixture, certificateFixture) {
	t.Helper()
	ca := issue(t, nil, 1, x509.ExtKeyUsageAny, false)
	serv := issue(t, &ca, 2, x509.ExtKeyUsageServerAuth, false)
	status := issue(t, &ca, 3, x509.ExtKeyUsageClientAuth, false)
	metrics := issue(t, &ca, 4, x509.ExtKeyUsageClientAuth, false)
	dir := t.TempDir()
	write := func(name string, data []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, data, 0600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	cfg := Config{Listen: "127.0.0.1:0", CertificateFile: write("server.crt", serv.certPEM), KeyFile: write("server.key", serv.keyPEM), ClientCAFile: write("clients.crt", ca.certPEM), Clients: []Client{{Fingerprint: fingerprint(status), Role: "status"}, {Fingerprint: fingerprint(metrics), Role: "metrics"}}}
	return cfg, ca, status, metrics
}

func TestTLSRoutesAndShutdown(t *testing.T) {
	cfg, ca, status, metrics := fixture(t)
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx, listener) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(6 * time.Second):
			t.Error("shutdown did not finish")
		}
	})
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(ca.certPEM)
	request := func(cert *certificateFixture, method, path string) (int, string, error) {
		tlsCfg := &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS13}
		if cert != nil {
			tlsCfg.Certificates = []tls.Certificate{cert.cert}
		}
		transport := &http.Transport{TLSClientConfig: tlsCfg}
		defer transport.CloseIdleConnections()
		client := &http.Client{Transport: transport, Timeout: 2 * time.Second}
		req, _ := http.NewRequest(method, "https://"+listener.Addr().String()+path, nil)
		res, err := client.Do(req)
		if err != nil {
			return 0, "", err
		}
		defer res.Body.Close()
		body, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
		return res.StatusCode, string(body), nil
	}
	for _, tc := range []struct {
		cert         *certificateFixture
		method, path string
		want         int
		contains     string
	}{
		{&status, "GET", "/healthz", 200, `"alive":true`},
		{&status, "GET", "/readyz", 503, `"backup_ready":false`},
		{&status, "GET", "/api/v1/status", 200, `"phase":"development"`},
		{&metrics, "GET", "/metrics", 200, "urbackupos_metrics_snapshot_valid 0"},
		{&status, "GET", "/metrics", 403, ""},
		{&metrics, "GET", "/api/v1/status", 403, ""},
		{&metrics, "GET", "/healthz", 403, ""},
		{&status, "POST", "/api/v1/status", 405, ""},
		{&status, "GET", "/api/v1/status?token=MARKER_SECRET", 400, ""},
		{&status, "GET", "/api/v1/status?", 400, ""},
		{&status, "GET", "/unknown", 404, ""},
	} {
		t.Run(tc.method+tc.path+fmt.Sprint(tc.want), func(t *testing.T) {
			code, body, err := request(tc.cert, tc.method, tc.path)
			if err != nil || code != tc.want || !strings.Contains(body, tc.contains) {
				t.Fatalf("code=%d body=%s err=%v", code, body, err)
			}
			if strings.Contains(body, "MARKER_SECRET") {
				t.Fatal("reflected request secret")
			}
			if tc.path == "/metrics" && tc.want == 200 && strings.Contains(body, "urbackupos_jobs_running") {
				t.Fatal("invented valid business state")
			}
		})
	}
	unknown := issue(t, &ca, 5, x509.ExtKeyUsageClientAuth, false)
	expired := issue(t, &ca, 6, x509.ExtKeyUsageClientAuth, true)
	wrongUsage := issue(t, &ca, 7, x509.ExtKeyUsageServerAuth, false)
	foreignCA := issue(t, nil, 8, x509.ExtKeyUsageAny, false)
	foreign := issue(t, &foreignCA, 9, x509.ExtKeyUsageClientAuth, false)
	for _, cert := range []*certificateFixture{nil, &unknown, &expired, &wrongUsage, &foreign} {
		if code, _, err := request(cert, "GET", "/healthz"); err == nil {
			t.Fatalf("unauthorized TLS identity accepted, status %d", code)
		}
	}
	if code, _, err := request(&status, "GET", "/healthz"); err != nil || code != 200 {
		t.Fatalf("server unhealthy after negative tests: %d %v", code, err)
	}
	httpClient := &http.Client{Timeout: time.Second}
	res, err := httpClient.Get("http://" + listener.Addr().String() + "/healthz")
	if err == nil {
		res.Body.Close()
		if res.StatusCode == 200 {
			t.Fatal("plaintext success")
		}
	}
}

func TestPrivateListenNeedsExplicitSwitchAndStaysNarrow(t *testing.T) {
	cfg, _, _, _ := fixture(t)
	for _, tc := range []struct {
		listen string
		allow  bool
		gate   bool // refused by the listen-address gate itself
	}{
		{"192.168.1.173:8443", false, true},
		{"192.168.1.173:8443", true, false},
		{"0.0.0.0:8443", true, true},
		{"[::]:8443", true, true},
		{"8.8.8.8:8443", true, true},
		{"169.254.1.1:8443", true, true},
	} {
		c := cfg
		c.Clients = append([]Client(nil), cfg.Clients...)
		c.Listen, c.AllowPrivateListen = tc.listen, tc.allow
		_, err := New(c)
		if err == nil {
			t.Fatal("accepted", tc.listen)
		}
		if gate := err.Error() == "invalid development server configuration"; gate != tc.gate {
			t.Fatalf("%s allow=%v: %v", tc.listen, tc.allow, err)
		}
	}
}

func TestConfigurationFailsClosed(t *testing.T) {
	cfg, _, _, _ := fixture(t)
	for _, change := range []func(*Config){
		func(c *Config) { c.Listen = "0.0.0.0:8443" },
		func(c *Config) { c.Listen = "localhost:8443" },
		func(c *Config) { c.Clients = nil },
		func(c *Config) { c.Clients[0].Role = "admin" },
		func(c *Config) { c.Clients[0].Fingerprint = "unknown" },
		func(c *Config) { c.Clients = append(c.Clients, c.Clients[0]) },
		func(c *Config) { c.CertificateFile = "relative.crt" },
		func(c *Config) { c.KeyFile = c.CertificateFile },
	} {
		copy := cfg
		copy.Clients = append([]Client(nil), cfg.Clients...)
		change(&copy)
		if _, err := New(copy); err == nil {
			t.Fatal("accepted invalid config")
		}
	}
}

func TestHandlerCannotBypassTLS(t *testing.T) {
	cfg, _, _, _ := fixture(t)
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, state := range []*tls.ConnectionState{nil, {PeerCertificates: []*x509.Certificate{{}}}} {
		req := httptest.NewRequest("GET", "https://localhost/healthz", nil)
		req.TLS = state
		w := httptest.NewRecorder()
		s.http.Handler.ServeHTTP(w, req)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("unverified identity accepted: %d", w.Code)
		}
	}
}

// The server leaf is loaded at startup. A replacement must neither reset
// persistent state nor change which clients are authenticated.
func TestServerTLSKeyPairRotationPreservesStateAndClientTrust(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("state platform unqualified")
	}
	cfg, ca, clientCert, _ := fixture(t)
	cfg.StateDir = filepath.Join(t.TempDir(), "state")
	ctx := context.Background()
	store, err := state.Initialize(ctx, cfg.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CreateSource(ctx, state.Source{ID: "rotation-source", Kind: "linux"}); err != nil {
		store.Close()
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	initialPEM, err := os.ReadFile(cfg.CertificateFile)
	if err != nil {
		t.Fatal(err)
	}
	initial, _ := pem.Decode(initialPEM)
	if initial == nil {
		t.Fatal("missing initial server leaf")
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(ca.certPEM) {
		t.Fatal("missing test trust root")
	}
	probe := func(t *testing.T, wantLeaf []byte) {
		t.Helper()
		s, err := New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		l, err := net.Listen("tcp", cfg.Listen)
		if err != nil {
			t.Fatal(err)
		}
		serveCtx, cancel := context.WithCancel(ctx)
		done := make(chan error, 1)
		go func() { done <- s.Serve(serveCtx, l) }()
		defer func() {
			cancel()
			select {
			case err := <-done:
				if err != nil {
					t.Error(err)
				}
			case <-time.After(6 * time.Second):
				t.Error("server shutdown did not finish")
			}
		}()
		get := func(clientCerts []tls.Certificate) (*http.Response, error) {
			transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, Certificates: clientCerts, MinVersion: tls.VersionTLS13}, DisableKeepAlives: true}
			return (&http.Client{Transport: transport, Timeout: 2 * time.Second}).Get("https://" + l.Addr().String() + "/api/v1/status")
		}
		resp, err := get([]tls.Certificate{clientCert.cert})
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.TLS == nil || len(resp.TLS.PeerCertificates) == 0 || !bytes.Equal(resp.TLS.PeerCertificates[0].Raw, wantLeaf) {
			t.Fatal("handshake did not present expected server leaf")
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		if err != nil || resp.StatusCode != http.StatusOK || !bytes.Contains(body, []byte(`"state_available":true`)) || !bytes.Contains(body, []byte(`"sources":1`)) {
			t.Fatalf("persistent state not visible through mTLS: status=%d, read error=%v", resp.StatusCode, err)
		}
		if resp, err := get(nil); err == nil {
			resp.Body.Close()
			t.Fatal("TLS accepted a connection without a client certificate")
		} else {
			// TLS over TCP exposes the peer alert as a net.OpError, not
			// a tls.AlertError. Distinguish it from timeouts and resets.
			var opErr *net.OpError
			if !errors.As(err, &opErr) || opErr.Op != "remote error" || opErr.Err == nil || opErr.Err.Error() != "tls: certificate required" {
				t.Fatalf("want peer TLS certificate_required alert, got %v", err)
			}
		}
	}
	probe(t, initial.Bytes)

	rotated := issue(t, &ca, 20, x509.ExtKeyUsageServerAuth, false)
	if err := os.WriteFile(cfg.CertificateFile, rotated.certPEM, 0600); err != nil {
		t.Fatal(err)
	}
	if s, err := New(cfg); err == nil {
		s.Close()
		t.Fatal("server accepted a certificate paired with the old key")
	}
	if err := os.WriteFile(cfg.KeyFile, rotated.keyPEM, 0600); err != nil {
		t.Fatal(err)
	}
	probe(t, rotated.der)
}

func TestExpiredServerCertificateIsRejectedAtStartup(t *testing.T) {
	cfg, ca, _, _ := fixture(t)
	expired := issue(t, &ca, 20, x509.ExtKeyUsageServerAuth, true)
	if err := os.WriteFile(cfg.CertificateFile, expired.certPEM, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg.KeyFile, expired.keyPEM, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := New(cfg); err == nil {
		t.Fatal("expired server certificate accepted at startup")
	}
}

func TestCanceledContextClosesListener(t *testing.T) {
	cfg, _, _, _ := fixture(t)
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Serve(ctx, l); err != context.Canceled {
		t.Fatalf("canceled start: %v", err)
	}
	if conn, err := net.DialTimeout("tcp", l.Addr().String(), time.Second); err == nil {
		conn.Close()
		t.Fatal("listener remained open")
	}
}

func TestPrivateKeyPermissionsAndTrustFileBoundaries(t *testing.T) {
	cfg, _, _, _ := fixture(t)
	if err := os.Chmod(cfg.KeyFile, 0644); err != nil {
		t.Fatal(err)
	}
	// POSIX mode bits are not the Windows ACL model.
	if runtime.GOOS != "windows" {
		if _, err := New(cfg); err == nil {
			t.Fatal("world-readable private key accepted")
		}
	}
	if err := os.Chmod(cfg.KeyFile, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg.ClientCAFile, []byte("invalid CA"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := New(cfg); err == nil {
		t.Fatal("invalid CA accepted")
	}
	if err := os.WriteFile(cfg.ClientCAFile, bytes.Repeat([]byte("x"), (64<<10)+1), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := New(cfg); err == nil {
		t.Fatal("oversized trust input accepted")
	}
}

func TestConnectionCapacityIsReleasedOnlyOnce(t *testing.T) {
	left, right := net.Pipe()
	defer right.Close()
	slots := make(chan struct{}, 1)
	slots <- struct{}{}
	conn := &limitedConn{Conn: left, Release: func() { <-slots }}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	if len(slots) != 0 {
		t.Fatal("capacity not released")
	}
	done := make(chan struct{})
	go func() { _ = conn.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("double close blocked")
	}
}

type queuedListener struct{ connections []net.Conn }

func (l *queuedListener) Accept() (net.Conn, error) {
	if len(l.connections) == 0 {
		return nil, io.EOF
	}
	c := l.connections[0]
	l.connections = l.connections[1:]
	return c, nil
}
func (l *queuedListener) Close() error   { return nil }
func (l *queuedListener) Addr() net.Addr { return &net.TCPAddr{} }

func TestConnectionLimitRejectsExcessAndRecovers(t *testing.T) {
	first, peer1 := net.Pipe()
	defer peer1.Close()
	excess, peer2 := net.Pipe()
	defer peer2.Close()
	queue := &queuedListener{connections: []net.Conn{first, excess}}
	l := &limitedListener{Listener: queue, Slots: make(chan struct{}, 1)}
	accepted, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = l.Accept(); err != io.EOF {
		t.Fatalf("excess accepted: %v", err)
	}
	_ = peer2.SetReadDeadline(time.Now().Add(time.Second))
	if _, err = peer2.Read(make([]byte, 1)); err != io.EOF {
		t.Fatalf("excess not closed: %v", err)
	}
	_ = accepted.Close()
	next, peer3 := net.Pipe()
	defer peer3.Close()
	queue.connections = []net.Conn{next}
	recovered, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	_ = recovered.Close()
}
