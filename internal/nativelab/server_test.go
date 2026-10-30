//go:build linux && amd64

package nativelab

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/restgateway"
	"ur-backupos/internal/restreceiver"
	"ur-backupos/internal/server"
	"ur-backupos/internal/state"
)

func TestNativeManagedServerUsesDurableAgentIdentity(t *testing.T) {
	l := newLab(t)
	binary := os.Getenv("URBACKUPOS_NATIVE_REST_SERVER_BIN")
	if binary == "" {
		t.Skip("explicit native rest-server opt-in required")
	}
	ctx := context.Background()
	nativeRoot := filepath.Join(l.root, "native-root")
	parent := filepath.Join(nativeRoot, "s-source")
	if e := os.MkdirAll(parent, 0o700); e != nil {
		t.Fatal(e)
	}
	l.repo = filepath.Join(parent, "r-repo")
	l.run(t, 0, "init", "--repository-version", "2")
	receiver, e := restreceiver.Initialize(ctx, restreceiver.Config{Binary: binary, DataDirectory: nativeRoot, RuntimeDirectory: filepath.Join(l.root, "rx"), QuotaBytes: 20 << 20})
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() {
		if e := receiver.Close(); e != nil {
			t.Error(e)
		}
	})
	ca := issueNetworkCertificate(t, nil, 200, false)
	serverCertificate := issueNetworkCertificate(t, &ca, 201, true)
	agentCertificate := issueNetworkCertificate(t, &ca, 202, false)
	adminCertificate := issueNetworkCertificate(t, &ca, 203, false)
	roots := x509.NewCertPool()
	roots.AddCert(ca.parsed)
	credential, e := access.VerifyClientCertificate(agentCertificate.parsed, roots, nil, time.Now())
	if e != nil {
		t.Fatal(e)
	}
	adminCredential, e := access.VerifyClientCertificate(adminCertificate.parsed, roots, nil, time.Now())
	if e != nil {
		t.Fatal(e)
	}
	write := func(name string, data []byte) string {
		t.Helper()
		path := filepath.Join(l.root, name)
		if e := os.WriteFile(path, data, 0o600); e != nil {
			t.Fatal(e)
		}
		return path
	}
	cfg := server.Config{Listen: "127.0.0.1:0", CertificateFile: write("server-cert.pem", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: serverCertificate.parsed.Raw})), KeyFile: write("synthetic-server-key.pem", serverCertificate.pem), ClientCAFile: write("public-ca.pem", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ca.parsed.Raw})), StateDir: filepath.Join(l.root, "state"), ManagedIdentities: true, Clients: []server.Client{{ID: "admin", Role: "administrator", Fingerprint: adminCredential.Fingerprint()}}}
	store, e := state.Initialize(ctx, cfg.StateDir)
	if e != nil {
		t.Fatal(e)
	}
	for _, e := range []error{store.CreateSource(ctx, state.Source{ID: "source", Kind: "linux"}), store.CreateTarget(ctx, state.Target{ID: "repo", Kind: "local"}), store.CreatePolicy(ctx, state.Policy{ID: "policy", SourceID: "source", TargetID: "repo"})} {
		if e != nil {
			store.Close()
			t.Fatal(e)
		}
	}
	token, e := store.InviteIdentity(ctx, access.Principal{ID: "agent", Role: access.Agent, SourceIDs: []string{"source"}, RepositoryIDs: []string{"repo"}}, credential, time.Now())
	if e != nil {
		store.Close()
		t.Fatal(e)
	}
	if e = store.Close(); e != nil {
		t.Fatal(e)
	}
	binding := []restgateway.Binding{{SourceID: "source", RepositoryID: "repo"}}
	bad := cfg
	bad.ManagedIdentities = false
	if candidate, e := server.NewWithReceiver(bad, receiver, binding); e == nil {
		candidate.Close()
		t.Fatal("native transport accepted unmanaged identity mode")
	}
	if candidate, e := server.NewWithReceiver(cfg, receiver, []restgateway.Binding{{SourceID: "source", RepositoryID: "foreign"}}); e == nil {
		candidate.Close()
		t.Fatal("native transport accepted unconfigured policy binding")
	}
	unsafeKey := filepath.Join(nativeRoot, "synthetic-test-key.pem")
	if e = os.WriteFile(unsafeKey, serverCertificate.pem, 0o600); e != nil {
		t.Fatal(e)
	}
	bad = cfg
	bad.KeyFile = unsafeKey
	if candidate, e := server.NewWithReceiver(bad, receiver, binding); e == nil {
		candidate.Close()
		t.Fatal("receiver data root exposed server trust material")
	}
	if e = os.Remove(unsafeKey); e != nil {
		t.Fatal(e)
	}
	if !receiver.Available() {
		t.Fatal("rejected constructor consumed caller's receiver")
	}
	frontend, e := server.NewWithReceiver(cfg, receiver, binding)
	if e != nil {
		t.Fatal(e)
	}
	listener, e := net.Listen("tcp", cfg.Listen)
	if e != nil {
		frontend.Close()
		t.Fatal(e)
	}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	var serveErr error
	go func() { serveErr = frontend.Serve(runCtx, listener); close(done) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(7 * time.Second):
			t.Error("managed native server did not stop")
			frontend.Close()
		}
	})
	origin := "https://" + listener.Addr().String()
	clientFor := func(cert networkCertificate) *http.Client {
		tr := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, Certificates: []tls.Certificate{cert.certificate}, MinVersion: tls.VersionTLS13}, MaxConnsPerHost: 1}
		t.Cleanup(tr.CloseIdleConnections)
		return &http.Client{Transport: tr, Timeout: 10 * time.Second}
	}
	agentClient, adminClient := clientFor(agentCertificate), clientFor(adminCertificate)
	var agentConnection net.Conn
	call := func(client *http.Client, method, path string, body any, want int) []byte {
		t.Helper()
		var data []byte
		if body != nil {
			var e error
			data, e = json.Marshal(body)
			if e != nil {
				t.Fatal(e)
			}
		}
		req, e := http.NewRequest(method, origin+path, bytes.NewReader(data))
		if e != nil {
			t.Fatal(e)
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if client == agentClient {
			req = req.WithContext(httptrace.WithClientTrace(req.Context(), &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) {
				if agentConnection == nil {
					agentConnection = info.Conn
				} else if agentConnection != info.Conn {
					t.Error("agent request did not reuse existing TLS connection")
				}
			}}))
		}
		response, e := client.Do(req)
		if e != nil {
			t.Fatal("managed TLS request failed")
		}
		output, e := io.ReadAll(io.LimitReader(response.Body, 1<<20))
		response.Body.Close()
		if e != nil {
			t.Fatal(e)
		}
		if response.StatusCode != want {
			t.Fatalf("%s %s: status %d want %d", method, path, response.StatusCode, want)
		}
		if response.Header.Get("Cache-Control") != "no-store" {
			t.Fatal("cacheable managed response")
		}
		return output
	}
	call(agentClient, "GET", restgateway.Prefix+"repo/config", nil, 401)
	call(agentClient, "POST", "/api/v1/identities/enroll", map[string]string{"token": token}, 200)
	call(agentClient, "GET", restgateway.Prefix+"repo/config", nil, 200)
	call(agentClient, "GET", restgateway.Prefix+"foreign/config", nil, 404)
	call(adminClient, "GET", restgateway.Prefix+"repo/config", nil, 404)
	call(adminClient, "GET", "/readyz", nil, 503)
	source := filepath.Join(l.root, "source")
	generateDataset(t, source)
	expected, e := manifest(source)
	if e != nil {
		t.Fatal(e)
	}
	remote := l
	remote.repo = "rest:" + origin + restgateway.Prefix + "repo/"
	summary, e := parseSummary(runNetworkRestic(t, remote, cfg.ClientCAFile, agentCertificate, "backup", "--host", "source", "--", source))
	if e != nil {
		t.Fatal("managed network backup summary rejected")
	}
	if e = os.Rename(source, filepath.Join(l.root, "source-hidden")); e != nil {
		t.Fatal(e)
	}
	target := filepath.Join(l.root, "managed-restore")
	runNetworkRestic(t, remote, cfg.ClientCAFile, agentCertificate, "restore", summary.SnapshotID+":"+source, "--target", target, "--verify", "--overwrite", "never")
	actual, e := manifest(target)
	if e != nil || !reflect.DeepEqual(expected, actual) {
		t.Fatal("managed server native restore differs", e)
	}
	call(adminClient, "POST", "/api/v1/identities/revoke", map[string]string{"id": "agent"}, 200)
	call(agentClient, "GET", restgateway.Prefix+"repo/config", nil, 401)
	if e = receiver.Close(); e != nil {
		t.Fatal(e)
	}
	select {
	case <-done:
		if serveErr == nil || !strings.Contains(serveErr.Error(), "native receiver stopped unexpectedly") {
			t.Fatal("receiver loss did not fail managed server", serveErr)
		}
	case <-time.After(7 * time.Second):
		t.Fatal("server ignored native receiver loss")
	}
	l.run(t, 0, "check", "--read-data")
	t.Log("actual managed server: pending invitation denied, enrollment, scoped native backup/restore, admin denial, readiness held, durable revoke on same TLS connection, receiver failure and healthy repository check passed")
}
