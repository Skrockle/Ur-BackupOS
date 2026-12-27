package server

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
	"runtime"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/agentclient"
	"ur-backupos/internal/agentwire"
	"ur-backupos/internal/pki"
	"ur-backupos/internal/secrets"
	"ur-backupos/internal/state"
)

func TestManagedEnrollmentRotationAndLiveConnectionRevocation(t *testing.T) {
	t.Run("external-certificates", func(t *testing.T) { testManagedLifecycle(t, false) })
	t.Run("offline-encrypted-pki", func(t *testing.T) { testManagedLifecycle(t, true) })
}

func testManagedLifecycle(t *testing.T, offline bool) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("state platform unqualified")
	}
	cfg, ca, bootstrap, _ := fixture(t)
	cfg.ManagedIdentities = true
	cfg.Clients[0].ID = "admin"
	cfg.Clients[0].Role = "administrator"
	cfg.StateDir = filepath.Join(t.TempDir(), "state")
	ctx := context.Background()
	first := issue(t, &ca, 10, x509.ExtKeyUsageClientAuth, false)
	second := issue(t, &ca, 11, x509.ExtKeyUsageClientAuth, false)
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(ca.certPEM)
	clientConfigs := map[string]agentclient.Config{}
	if offline {
		// Server TLS and client issuance have independent trust roots. CA and
		// client encryption identities are deliberately different as in deployment.
		base := t.TempDir()
		serverCAFile := filepath.Join(base, "server-ca.pem")
		if e := os.WriteFile(serverCAFile, ca.certPEM, 0o600); e != nil {
			t.Fatal(e)
		}
		issuerKeys := filepath.Join(base, "issuer-keys")
		clientKeys := filepath.Join(base, "client-keys")
		authority := filepath.Join(base, "authority")
		for _, dir := range []string{issuerKeys, clientKeys} {
			if err := secrets.InitializeIdentity(dir); err != nil {
				t.Fatal(err)
			}
		}
		if err := pki.InitializeAuthority(authority, filepath.Join(issuerKeys, "recipient.txt")); err != nil {
			t.Fatal(err)
		}
		cfg.ClientCAFile = filepath.Join(authority, "ca.pem")
		caPEM, err := os.ReadFile(cfg.ClientCAFile)
		if err != nil || !roots.AppendCertsFromPEM(caPEM) {
			t.Fatal("offline CA", err)
		}
		generate := func(name string) certificateFixture {
			t.Helper()
			request := filepath.Join(base, name+"-request")
			issued := filepath.Join(base, name+"-issued")
			if err := pki.CreateRequest(request, filepath.Join(clientKeys, "recipient.txt")); err != nil {
				t.Fatal(err)
			}
			if err := pki.Issue(authority, filepath.Join(issuerKeys, "identity.txt"), filepath.Join(request, "request.pem"), issued); err != nil {
				t.Fatal(err)
			}
			certFile := filepath.Join(issued, "certificate.pem")
			client, err := pki.LoadClient(request, filepath.Join(clientKeys, "identity.txt"), certFile, roots)
			if err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(certFile)
			if err != nil {
				t.Fatal(err)
			}
			clientConfigs[name] = agentclient.Config{ServerCAFile: serverCAFile, ClientCAFile: cfg.ClientCAFile, RequestDirectory: request, IdentityFile: filepath.Join(clientKeys, "identity.txt"), CertificateFile: certFile, Binding: agentwire.Binding{SourceID: "source", RepositoryID: "repo", PolicyIDs: []string{"policy"}}}
			return certificateFixture{cert: client, der: client.Certificate[0], certPEM: data}
		}
		first, second, bootstrap = generate("first"), generate("second"), generate("admin")
		cfg.Clients = []Client{{ID: "admin", Role: "administrator", Fingerprint: fingerprint(bootstrap)}}
	}
	leaf, err := x509.ParseCertificate(first.der)
	if err != nil {
		t.Fatal(err)
	}
	credential, err := access.VerifyClientCertificate(leaf, roots, nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	store, err := state.Initialize(ctx, cfg.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, err := range []error{store.CreateSource(ctx, state.Source{ID: "source", Kind: "linux"}), store.CreateTarget(ctx, state.Target{ID: "repo", Kind: "local"}), store.CreatePolicy(ctx, state.Policy{ID: "policy", SourceID: "source", TargetID: "repo"}), store.Enqueue(ctx, state.Job{ID: "job", PolicyID: "policy"})} {
		if err != nil {
			t.Fatal(err)
		}
	}
	token, err := store.InviteIdentity(ctx, access.Principal{ID: "agent", Role: access.Agent, SourceIDs: []string{"source"}, RepositoryIDs: []string{"repo"}}, credential, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	store.Close()
	server, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	listener, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		t.Fatal(err)
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- server.Serve(runCtx, listener) }()
	clientFor := func(cert certificateFixture) *http.Client {
		transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, Certificates: []tls.Certificate{cert.cert}, MinVersion: tls.VersionTLS13}, MaxConnsPerHost: 1}
		t.Cleanup(transport.CloseIdleConnections)
		return &http.Client{
			Transport:     transport,
			Timeout:       10 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
	}
	oldClient, newClient, adminClient := clientFor(first), clientFor(second), clientFor(bootstrap)
	// Respond to enrollment without reflecting the submitted credential in
	// response headers (including redirects) or the response body.
	assertTokenNotEchoed := func(response *http.Response, body []byte, presented string) {
		t.Helper()
		if presented == "" || bytes.Contains(body, []byte(presented)) {
			t.Fatal("enrollment token missing from fixture or echoed in response body")
		}
		for name, values := range response.Header {
			if strings.Contains(name, presented) {
				t.Fatal("enrollment token echoed in response header name")
			}
			for _, value := range values {
				if strings.Contains(value, presented) {
					t.Fatal("enrollment token echoed in response header value")
				}
			}
		}
	}
	connections := map[*http.Client]net.Conn{}
	call := func(client *http.Client, method, path string, body any, want int) []byte {
		t.Helper()
		var data []byte
		if body != nil {
			data, err = json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
		}
		req, _ := http.NewRequest(method, "https://"+listener.Addr().String()+path, bytes.NewReader(data))
		req.Header.Set("Content-Type", "application/json")
		{
			req = req.WithContext(httptrace.WithClientTrace(req.Context(), &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) {
				if connections[client] == nil {
					connections[client] = info.Conn
				} else if info.Conn != connections[client] {
					t.Error("test did not reuse the old TLS connection")
				}
			}}))
		}
		response, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		output, err := io.ReadAll(response.Body)
		response.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if response.StatusCode != want {
			t.Fatalf("%s %s: got %d want %d", method, path, response.StatusCode, want)
		}
		if path == "/api/v1/identities/enroll" {
			assertTokenNotEchoed(response, output, body.(map[string]string)["token"])
		}
		if response.Header.Get("Cache-Control") != "no-store" {
			t.Fatal("cacheable identity response")
		}
		return output
	}
	call(oldClient, "GET", "/api/v1/jobs/job", nil, 401)
	badClient := clientFor(first)
	for _, tc := range []struct{ body, origin string }{
		{`{"token":"` + token + `","role":"administrator"}`, ""},
		{`{"token":"` + token + `","token":"` + token + `"}`, ""},
		{`{"token":"` + token + `"}`, "https://untrusted.invalid"},
		{`{"token":"` + token + `"}` + strings.Repeat(" ", (16<<10)+1), ""},
	} {
		req, _ := http.NewRequest("POST", "https://"+listener.Addr().String()+"/api/v1/identities/enroll", strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		if tc.origin != "" {
			req.Header.Set("Origin", tc.origin)
		}
		response, err := badClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		output, readErr := io.ReadAll(response.Body)
		response.Body.Close()
		if readErr != nil {
			t.Fatal(readErr)
		}
		assertTokenNotEchoed(response, output, token)
		if response.StatusCode != 400 {
			t.Fatal("invalid enrollment input was not rejected")
		}
	}
	call(oldClient, "POST", "/api/v1/identities/enroll", map[string]string{"token": token}, 200)
	call(oldClient, "POST", "/api/v1/identities/enroll", map[string]string{"token": token}, 403)
	claim, e := server.state.ClaimNext(ctx, time.Now().UTC(), 1, time.Minute)
	if e != nil {
		t.Fatal(e)
	}
	if e = server.state.BindAgentDispatch(ctx, claim, "agent", time.Now().UTC()); e != nil {
		t.Fatal(e)
	}
	offers := call(oldClient, "GET", "/api/v1/agent/offers", nil, 200)
	var assigned []agentwire.Offer
	if json.Unmarshal(offers, &assigned) != nil || len(assigned) != 1 || assigned[0].ExecutionID != claim.ExecutionID || bytes.Contains(offers, []byte(claim.Token)) {
		t.Fatal("invalid or secret-bearing offer")
	}
	call(adminClient, "GET", "/api/v1/agent/offers", nil, 403)
	// Without the dispatch owner the grant route releases nothing, and only the
	// agent role reaches it at all.
	grant := agentwire.GrantRequest{ProtocolVersion: agentwire.GrantVersion, JobID: claim.ID, ExecutionID: claim.ExecutionID}
	call(oldClient, "POST", "/api/v1/agent/grant", grant, 404)
	call(adminClient, "POST", "/api/v1/agent/grant", grant, 403)
	observation := agentwire.Status{ProtocolVersion: 1, JobID: claim.ID, ExecutionID: claim.ExecutionID, Sequence: 1, Phase: "uploading"}
	var productFirst, productSecond *agentclient.Client
	var firstWatch, secondWatch *agentclient.Watch
	if offline {
		local := clientConfigs["first"]
		local.ControllerURL = "https://" + listener.Addr().String()
		productFirst, e = agentclient.New(local)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(productFirst.Close)
		work, e := productFirst.Poll(ctx)
		if e != nil || len(work) != 1 {
			t.Fatal("actual agent could not poll managed server", e)
		}
		if e = productFirst.Report(ctx, work[0], observation); e != nil {
			t.Fatal("actual agent could not report progress", e)
		}
		firstWatch, e = productFirst.Watch(ctx, work[0], time.Minute)
		if e != nil {
			t.Fatal("actual agent could not watch managed dispatch", e)
		}
		t.Cleanup(firstWatch.Close)
	}
	call(oldClient, "POST", "/api/v1/agent/status", observation, 204)
	conflict := observation
	conflict.BytesObserved = 1
	call(oldClient, "POST", "/api/v1/agent/status", conflict, 403)
	success := observation
	success.Sequence = 2
	success.Phase = "committed"
	call(oldClient, "POST", "/api/v1/agent/status", success, 403)
	// Oversized requests may deliberately close a connection. Keep destructive
	// input probes separate from the connection used to prove live revocation.
	boundaryClient := clientFor(first)
	for _, tc := range []struct {
		method, path, body, origin string
		want                       int
	}{
		{"GET", "/api/v1/agent/offers?source=foreign", "", "", 400},
		{"POST", "/api/v1/agent/offers", "{}", "", 405},
		{"GET", "/api/v1/agent/grant", "", "", 405},
		{"POST", "/api/v1/agent/grant", `{"protocol_version":1,"job_id":"job","execution_id":"abc"}`, "", 400},
		{"POST", "/api/v1/agent/grant", `{"protocol_version":1,"job_id":"job","execution_id":"` + strings.Repeat("a", 32) + `","recipient":"age1x"}`, "", 400},
		{"POST", "/api/v1/agent/grant", "{}", "https://untrusted.invalid", 400},
		{"GET", "/api/v1/agent/offers", "", "https://untrusted.invalid", 400},
		{"POST", "/api/v1/agent/status", strings.Repeat(" ", agentwire.MaxStatusBytes) + "{}", "", 400},
		{"POST", "/api/v1/agent/status", `{"command":"untrusted"}`, "", 400},
		{"POST", "/api/v1/agent/status", `{"protocol_version":1,"protocol_version":1}`, "", 400},
		{"POST", "/api/v1/agent/status", "{}", "https://untrusted.invalid", 400},
	} {
		request, e := http.NewRequest(tc.method, "https://"+listener.Addr().String()+tc.path, strings.NewReader(tc.body))
		if e != nil {
			t.Fatal(e)
		}
		request.Header.Set("Content-Type", "application/json")
		if tc.origin != "" {
			request.Header.Set("Origin", tc.origin)
		}
		response, e := boundaryClient.Do(request)
		if e != nil {
			t.Fatal(e)
		}
		io.Copy(io.Discard, response.Body)
		response.Body.Close()
		if response.StatusCode != tc.want {
			t.Fatalf("agent boundary %s: %d want %d", tc.path, response.StatusCode, tc.want)
		}
	}
	call(oldClient, "POST", "/api/v1/agent/status", observation, 204)
	inventory, e := server.state.Inventory(ctx)
	if e != nil || inventory[0].State != "running" || inventory[0].Reference != "" {
		t.Fatal("wire observation fabricated success", e)
	}
	call(oldClient, "GET", "/api/v1/jobs/job", nil, 200)
	call(oldClient, "GET", "/api/v1/status", nil, 403)
	call(oldClient, "GET", "/metrics", nil, 403)
	call(oldClient, "POST", "/api/v1/identities/revoke", map[string]string{"id": "agent"}, 403)
	call(oldClient, "POST", "/api/v1/identities/rotate", map[string]string{"certificate_pem": string(bootstrap.certPEM)}, 403)
	output := call(oldClient, "POST", "/api/v1/identities/rotate", map[string]string{"certificate_pem": string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: second.der}))}, 200)
	var rotation struct {
		Token string `json:"token"`
	}
	if err = json.Unmarshal(output, &rotation); err != nil || rotation.Token == "" {
		t.Fatal("rotation receipt invalid")
	}
	call(oldClient, "GET", "/api/v1/identity", nil, 200)
	call(newClient, "POST", "/api/v1/identities/enroll", map[string]string{"token": rotation.Token}, 200)
	call(oldClient, "GET", "/api/v1/jobs/job", nil, 401)
	call(newClient, "GET", "/api/v1/jobs/job", nil, 200)
	call(newClient, "GET", "/api/v1/agent/offers", nil, 200)
	call(oldClient, "GET", "/api/v1/agent/offers", nil, 401)
	if offline {
		if _, e = productFirst.Poll(ctx); e == nil {
			t.Fatal("rotated product client retained access")
		}
		select {
		case <-firstWatch.Context().Done():
		case <-time.After(3 * time.Second):
			t.Fatal("rotation did not stop existing dispatch watch")
		}
		local := clientConfigs["second"]
		local.ControllerURL = "https://" + listener.Addr().String()
		productSecond, e = agentclient.New(local)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(productSecond.Close)
		work, e := productSecond.Poll(ctx)
		if e != nil || len(work) != 1 {
			t.Fatal("rotated product client lost valid dispatch", e)
		}
		secondWatch, e = productSecond.Watch(ctx, work[0], time.Minute)
		if e != nil {
			t.Fatal("rotated agent could not watch dispatch", e)
		}
		t.Cleanup(secondWatch.Close)
	}
	call(adminClient, "POST", "/api/v1/identities/revoke", map[string]string{"id": "agent"}, 200)
	if offline {
		if _, e = productSecond.Poll(ctx); e == nil {
			t.Fatal("revoked product client retained access")
		}
		select {
		case <-secondWatch.Context().Done():
		case <-time.After(3 * time.Second):
			t.Fatal("revocation did not stop existing dispatch watch")
		}
		if current, e := server.state.InspectClaim(ctx, claim, time.Now().UTC()); e != nil || current.ExecutionID != claim.ExecutionID {
			t.Fatal("watchdog changed controller ownership or released resource locks", e)
		}
	}
	call(newClient, "GET", "/api/v1/jobs/job", nil, 401)
	call(newClient, "GET", "/api/v1/agent/offers", nil, 401)
	audit, err := server.state.IdentityAudit(ctx)
	if err != nil {
		t.Fatal(err)
	}
	serialized, _ := json.Marshal(audit)
	if strings.Contains(string(serialized), token) || strings.Contains(string(serialized), rotation.Token) {
		t.Fatal("token leaked into audit")
	}
	if audit.Revocations[0].Actor != "admin" {
		t.Fatal("remote revocation attributed to wrong actor")
	}
	cancel()
	if err = <-done; err != nil {
		t.Fatal(err)
	}
}

func TestManagedBootstrapCollisionRejectsStartupAndReleasesStore(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("state platform unqualified")
	}
	cfg, ca, client, _ := fixture(t)
	cfg.ManagedIdentities = true
	cfg.StateDir = filepath.Join(t.TempDir(), "state")
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(ca.certPEM)
	leaf, err := x509.ParseCertificate(client.der)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := access.VerifyClientCertificate(leaf, roots, nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	store, err := state.Initialize(context.Background(), cfg.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.InviteIdentity(context.Background(), access.Principal{ID: "managed-admin", Role: access.Administrator}, cert, time.Now()); err != nil {
		t.Fatal(err)
	}
	store.Close()
	if server, err := New(cfg); err == nil {
		server.Close()
		t.Fatal("managed certificate bypassed static separation")
	}
	store, err = state.Open(context.Background(), cfg.StateDir)
	if err != nil {
		t.Fatal("failed constructor kept state locked", err)
	}
	store.Close()
}

func TestRecoveredVaultStateCannotStartNetworkServer(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("native state protection unqualified")
	}
	cfg, _, _, _ := fixture(t)
	ctx := context.Background()
	base := t.TempDir()
	keys, recovery := filepath.Join(base, "key"), filepath.Join(base, "recovery-key")
	for _, path := range []string{keys, recovery} {
		if err := secrets.InitializeIdentity(path); err != nil {
			t.Fatal(err)
		}
	}
	source, err := state.Initialize(ctx, filepath.Join(base, "source"))
	if err != nil {
		t.Fatal(err)
	}
	if err = source.InitializeVault(ctx, state.LocalVaultCaller(), filepath.Join(keys, "recipient.txt")); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(base, "archive")
	if err = source.ExportVaultRecovery(ctx, state.LocalVaultCaller(), filepath.Join(keys, "identity.txt"), filepath.Join(recovery, "recipient.txt"), filepath.Join(base, "stage"), archive); err != nil {
		t.Fatal(err)
	}
	if err = source.Close(); err != nil {
		t.Fatal(err)
	}
	cfg.StateDir = filepath.Join(base, "restored")
	if err = state.RestoreVaultRecovery(ctx, archive, filepath.Join(recovery, "identity.txt"), cfg.StateDir, filepath.Join(base, "restored-key")); err != nil {
		t.Fatal(err)
	}
	if server, err := New(cfg); err == nil {
		server.Close()
		t.Fatal("restored snapshot started network authorization")
	}
	reopened, err := state.Open(ctx, cfg.StateDir)
	if err != nil {
		t.Fatal("failed server retained state lock", err)
	}
	reopened.Close()
}
