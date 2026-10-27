package server

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/auditnet"
	"ur-backupos/internal/auditwire"
	"ur-backupos/internal/pki"
	"ur-backupos/internal/secrets"
	"ur-backupos/internal/state"
	"ur-backupos/internal/witness"
)

func TestIndependentWitnessAndFreshReadOnlyRecoveryAdministration(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("native storage unqualified")
	}
	ctx := context.Background()
	cfg, ca, collector, officer := fixture(t)
	base := t.TempDir()
	write := func(name string, data []byte) string {
		t.Helper()
		path := filepath.Join(base, name)
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	source, err := state.Initialize(ctx, filepath.Join(base, "source"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range []error{source.CreateSource(ctx, state.Source{ID: "nas", Kind: "qnap"}), source.CreateTarget(ctx, state.Target{ID: "repo", Kind: "local"}), source.CreatePolicy(ctx, state.Policy{ID: "daily", SourceID: "nas", TargetID: "repo"}), source.Enqueue(ctx, state.Job{ID: "backup", PolicyID: "daily"})} {
		if e != nil {
			t.Fatal(e)
		}
	}
	keys := filepath.Join(base, "vault-key")
	recovery := filepath.Join(base, "recovery-key")
	for _, path := range []string{keys, recovery} {
		if err := secrets.InitializeIdentity(path); err != nil {
			t.Fatal(err)
		}
	}
	if err = source.InitializeVault(ctx, state.LocalVaultCaller(), filepath.Join(keys, "recipient.txt")); err != nil {
		t.Fatal(err)
	}
	old := issue(t, &ca, 41, x509.ExtKeyUsageClientAuth, false)
	trust := x509.NewCertPool()
	trust.AppendCertsFromPEM(ca.certPEM)
	leaf, _ := x509.ParseCertificate(old.der)
	credential, err := access.VerifyClientCertificate(leaf, trust, nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	token, err := source.InviteIdentity(ctx, access.Principal{ID: "old-agent", Role: access.Agent, SourceIDs: []string{"nas"}, RepositoryIDs: []string{"repo"}}, credential, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = source.EnrollIdentity(ctx, token, credential, time.Now()); err != nil {
		t.Fatal(err)
	}
	status, err := source.AuditStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	external := filepath.Join(base, "external")
	independent, err := witness.Initialize(ctx, external, status.Instance, fingerprint(collector))
	if err != nil {
		t.Fatal(err)
	}
	independent.Close()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	service, err := auditnet.NewServer(auditnet.ServerConfig{Listen: "127.0.0.1:0", CertificateFile: cfg.CertificateFile, KeyFile: cfg.KeyFile, ClientCAFile: cfg.ClientCAFile, StateDir: external, RecoveryFingerprints: []string{fingerprint(officer)}})
	if err != nil {
		t.Fatal(err)
	}
	witnessCtx, stopWitness := context.WithCancel(ctx)
	defer stopWitness()
	witnessDone := make(chan error, 1)
	go func() { witnessDone <- service.Serve(witnessCtx, listener) }()
	endpoint := "https://" + listener.Addr().String()
	makeClient := func(name string, cert certificateFixture) (*auditnet.Client, string) {
		t.Helper()
		cc := auditnet.ClientConfig{URL: endpoint, CAFile: cfg.ClientCAFile, CertificateFile: write(name+".crt", cert.certPEM), KeyFile: write(name+".key", cert.keyPEM)}
		data, _ := json.Marshal(cc)
		path := write(name+".json", data)
		client, err := auditnet.LoadClient(path)
		if err != nil {
			t.Fatal(err)
		}
		return client, path
	}
	writer, _ := makeClient("collector", collector)
	authority, _ := makeClient("officer", officer)
	if err = source.PublishAudit(ctx, writer); err != nil {
		t.Fatal("real mTLS publication", err)
	}
	if _, err = writer.Recover(ctx, auditwire.RecoveryRequest{Instance: status.Instance, SourceEpoch: 1, RestoreID: auditwire.NewID(), Snapshot: strings.Repeat("a", 64), Admin: strings.Repeat("b", 64), Writer: strings.Repeat("c", 64)}); err == nil {
		t.Fatal("collector gained recovery rights")
	}
	archive := filepath.Join(base, "archive")
	if err = source.ExportVaultRecovery(ctx, state.LocalVaultCaller(), filepath.Join(keys, "identity.txt"), filepath.Join(recovery, "recipient.txt"), filepath.Join(base, "stage"), archive); err != nil {
		t.Fatal(err)
	}
	if err = source.PublishAudit(ctx, writer); err != nil {
		t.Fatal(err)
	}
	source.Close()
	cfg.StateDir = filepath.Join(base, "source")
	if unexpected, e := New(cfg); e == nil {
		unexpected.Close()
		t.Fatal("bound controller started without witness configuration")
	} else if !strings.Contains(e.Error(), "bound independent") {
		t.Fatal("missing-witness test rejected for unrelated reason", e)
	}
	restored := filepath.Join(base, "restored")
	if err = state.RestoreVaultRecovery(ctx, archive, filepath.Join(recovery, "identity.txt"), restored, filepath.Join(base, "restored-key")); err != nil {
		t.Fatal(err)
	}
	current, err := state.Open(ctx, restored)
	if err != nil {
		t.Fatal(err)
	}
	request := filepath.Join(base, "new-admin-request")
	if err = current.PrepareRecoveryAdministrator(ctx, filepath.Join(keys, "recipient.txt"), request); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(request, "request.pem"))
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(data)
	csr, err := x509.ParseCertificateRequest(block.Bytes)
	if err != nil || csr.CheckSignature() != nil {
		t.Fatal("new CSR", err)
	}
	caCert, _ := x509.ParseCertificate(ca.der)
	template := &x509.Certificate{SerialNumber: big.NewInt(99), NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	der, err := x509.CreateCertificate(rand.Reader, template, caCert, csr.PublicKey, ca.cert.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	adminFile := write("fresh-admin.crt", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	nextWriter := issue(t, &ca, 42, x509.ExtKeyUsageClientAuth, false)
	freshWriter, clientFile := makeClient("fresh-writer", nextWriter)
	if err = current.EnableRecoveryAdministration(ctx, authority, freshWriter, adminFile, cfg.ClientCAFile); err != nil {
		t.Fatal("controlled recovery grant", err)
	}
	if err = current.EnableRecoveryAdministration(ctx, authority, freshWriter, adminFile, cfg.ClientCAFile); err != nil {
		t.Fatal("grant retry", err)
	}
	if _, err = current.AuthenticateIdentity(ctx, credential.Fingerprint(), time.Now()); err == nil {
		t.Fatal("old identity survived recovery activation")
	}
	if _, err = current.ClaimNext(ctx, time.Now(), 8, time.Minute); err == nil {
		t.Fatal("administration grant enabled backend jobs")
	}
	current.Close()
	admin, err := pki.LoadClient(request, filepath.Join(keys, "identity.txt"), adminFile, trust)
	if err != nil {
		t.Fatal(err)
	}
	cfg.StateDir = restored
	cfg.AuditWitnessFile = clientFile
	cfg.Clients = []Client{{ID: "recovery-admin", Role: "administrator", Fingerprint: fingerprint(certificateFixture{der: der})}}
	serverListener, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Listen = serverListener.Addr().String()
	cfg.BrowserOrigin = "https://" + cfg.Listen
	controller, err := New(cfg)
	if err != nil {
		serverListener.Close()
		t.Fatal("fresh read-only administrator server", err)
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- controller.Serve(runCtx, serverListener) }()
	transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: trust, Certificates: []tls.Certificate{admin}, MinVersion: tls.VersionTLS13}, MaxConnsPerHost: 1}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 2 * time.Second}
	call := func(method string, want int) {
		t.Helper()
		request, _ := http.NewRequest(method, "https://"+serverListener.Addr().String()+"/api/v1/status", nil)
		response, err := client.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, response.Body)
		response.Body.Close()
		if response.StatusCode != want {
			t.Fatalf("recovery method %s got %d want %d", method, response.StatusCode, want)
		}
	}
	call("GET", 200)
	call("POST", 403)
	beforeBrowser, err := controller.state.AuditStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	browserClient := *client
	browserClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	loginRequest, _ := http.NewRequest("POST", cfg.BrowserOrigin+"/admin/login", nil)
	loginRequest.Header.Set("Origin", cfg.BrowserOrigin)
	loginRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	loginResponse, err := browserClient.Do(loginRequest)
	if err != nil {
		t.Fatal(err)
	}
	cookies := loginResponse.Cookies()
	loginResponse.Body.Close()
	if loginResponse.StatusCode != 303 || len(cookies) != 2 {
		t.Fatal("recovery browser authentication failed", loginResponse.StatusCode)
	}
	browserCall := func(path string, want int) {
		t.Helper()
		r, _ := http.NewRequest("GET", cfg.BrowserOrigin+path, nil)
		for _, c := range cookies {
			r.AddCookie(c)
		}
		res, err := browserClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != want {
			t.Fatal("recovery browser status", res.StatusCode, want)
		}
		if want == 200 && !strings.Contains(string(body), "Recoverybetrieb") {
			t.Fatal("missing read-only recovery banner")
		}
	}
	browserCall("/admin/overview", 200)
	browserCall("/admin/identities/revoke?id=old-agent", 403)
	afterBrowser, err := controller.state.AuditStatus(ctx)
	if err != nil || afterBrowser.VaultLocal != beforeBrowser.VaultLocal || afterBrowser.IdentityLocal != beforeBrowser.IdentityLocal {
		t.Fatal("recovery browser mutated domain audit", err)
	}

	newer := auditwire.RecoveryRequest{Instance: status.Instance, SourceEpoch: 2, RestoreID: auditwire.NewID(), Snapshot: strings.Repeat("d", 64), Admin: strings.Repeat("e", 64), Writer: strings.Repeat("f", 64)}
	if _, err = authority.Recover(ctx, newer); err != nil {
		t.Fatal(err)
	}
	call("GET", 503)
	browserCall("/admin/overview", 503)
	cancel()
	if err = <-done; err != nil {
		t.Fatal(err)
	}
	stopWitness()
	if err = <-witnessDone; err != nil {
		t.Fatal(err)
	}
}
