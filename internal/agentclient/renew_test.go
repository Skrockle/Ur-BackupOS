package agentclient

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"ur-backupos/internal/agentwire"
	"ur-backupos/internal/pki"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/secrets"
)

func TestRenewRotatesCertificateAndRecoversLostEnrollment(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("private PKI unqualified")
	}
	base := t.TempDir()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	offline, appliance, agent := filepath.Join(base, "offline"), filepath.Join(base, "appliance"), filepath.Join(base, "agent")
	for _, dir := range []string{offline, appliance, agent} {
		must(secrets.InitializeIdentity(dir))
	}
	root, interRequest, inter := filepath.Join(base, "root"), filepath.Join(base, "inter-request"), filepath.Join(base, "inter")
	must(pki.InitializeRoot(root, filepath.Join(offline, "recipient.txt")))
	must(pki.CreateIntermediateRequest(interRequest, filepath.Join(appliance, "recipient.txt")))
	must(pki.IssueIntermediate(root, filepath.Join(offline, "identity.txt"), filepath.Join(interRequest, "request.pem"), inter))
	roots := x509.NewCertPool()
	rootPEM, e := os.ReadFile(filepath.Join(root, "ca.pem"))
	must(e)
	roots.AppendCertsFromPEM(rootPEM)
	issuer, e := pki.LoadIntermediate(interRequest, filepath.Join(appliance, "identity.txt"), filepath.Join(inter, "intermediate.pem"), roots, time.Now())
	must(e)
	request := filepath.Join(base, "request")
	must(pki.CreateRequest(request, filepath.Join(agent, "recipient.txt")))
	files, e := privatefs.ReadBundle(request, "client-request-v1", []string{"request.pem", "client-key.age"})
	must(e)
	block, _ := pem.Decode(files["request.pem"])
	csr, e := x509.ParseCertificateRequest(block.Bytes)
	must(e)
	oldChain, e := issuer.IssueClient(csr.PublicKey, pki.MaxLeafLifetime, time.Now())
	must(e)
	certDir := filepath.Join(base, "cert")
	must(os.Mkdir(certDir, 0o700))
	certFile := filepath.Join(certDir, "certificate.pem")
	must(os.WriteFile(certFile, oldChain, 0o600))

	fp := func(der []byte) string { s := sha256.Sum256(der); return hex.EncodeToString(s[:]) }
	var mu sync.Mutex
	valid := map[string]bool{}
	pending := map[string]string{} // token -> fingerprint
	loseEnrollResponse := true
	serverDown := false
	oldServer := true
	oldBlock, _ := pem.Decode(oldChain)
	valid[fp(oldBlock.Bytes)] = true
	front := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		peer := fp(r.TLS.PeerCertificates[0].Raw)
		if serverDown {
			w.WriteHeader(503)
			return
		}
		switch r.URL.Path {
		case "/api/v1/agent/renew":
			var body struct {
				CSR  string `json:"csr_pem"`
				Long bool   `json:"long"`
			}
			data, _ := io.ReadAll(r.Body)
			if oldServer && strings.Contains(string(data), `"long"`) {
				w.WriteHeader(400)
				return
			}
			if !valid[peer] || json.Unmarshal(data, &body) != nil {
				w.WriteHeader(403)
				return
			}
			b, _ := pem.Decode([]byte(body.CSR))
			req, err := x509.ParseCertificateRequest(b.Bytes)
			if err != nil {
				w.WriteHeader(400)
				return
			}
			chain, err := issuer.IssueClient(req.PublicKey, pki.MaxLeafLifetime, time.Now())
			if body.Long {
				chain, err = issuer.IssueAgent(req.PublicKey, time.Now())
			}
			if err != nil {
				w.WriteHeader(503)
				return
			}
			nb, _ := pem.Decode(chain)
			token := "token-" + fp(nb.Bytes)[:8]
			pending[token] = fp(nb.Bytes) + "|" + peer
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]any{"certificate_pem": string(chain), "token": token, "not_after": time.Now().Add(24 * time.Hour)})
		case "/api/v1/identities/enroll":
			var body struct {
				Token string `json:"token"`
			}
			data, _ := io.ReadAll(r.Body)
			json.Unmarshal(data, &body)
			entry, ok := pending[body.Token]
			if !ok || entry[:64] != peer || !valid[entry[65:]] {
				w.WriteHeader(403)
				return
			}
			delete(pending, body.Token)
			valid[peer], valid[entry[65:]] = true, false
			if loseEnrollResponse {
				loseEnrollResponse = false
				w.WriteHeader(500)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"id":"agent","role":"agent"}`))
		case "/api/v1/agent/offers":
			if !valid[peer] {
				w.WriteHeader(403)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`[]`))
		default:
			w.WriteHeader(404)
		}
	}))
	front.Config.ErrorLog = log.New(io.Discard, "", 0)
	front.TLS = &tls.Config{MinVersion: tls.VersionTLS13, ClientCAs: roots, ClientAuth: tls.RequireAndVerifyClientCert, NextProtos: []string{"http/1.1"}}
	front.StartTLS()
	defer front.Close()
	serverCA := filepath.Join(base, "server-ca.pem")
	must(os.WriteFile(serverCA, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: front.Certificate().Raw}), 0o600))
	clientCA := filepath.Join(base, "client-ca.pem")
	must(os.WriteFile(clientCA, rootPEM, 0o600))
	cfg := Config{ControllerURL: front.URL, ServerCAFile: serverCA, ClientCAFile: clientCA, RequestDirectory: request, IdentityFile: filepath.Join(agent, "identity.txt"), CertificateFile: certFile, Binding: agentwire.Binding{SourceID: "source", RepositoryID: "repo", PolicyIDs: []string{"daily"}}}
	client, e := New(cfg)
	must(e)
	defer client.Close()
	ctx := context.Background()
	oldAfter := client.NotAfter()

	if state, err := client.Renew(ctx, time.Now()); err != nil || state != RenewNotDue {
		t.Fatal("fresh certificate renewed", state, err)
	}
	later := time.Now().Add(17 * time.Hour)
	// The enrollment answer is lost: the server switched, the agent did not.
	if _, err := client.Renew(ctx, later); err == nil {
		t.Fatal("lost enrollment reported success")
	}
	if _, err := os.Stat(certFile + ".next"); err != nil {
		t.Fatal("pending certificate not kept", err)
	}
	// While the server is unreachable or failing, ".next" is kept.
	mu.Lock()
	serverDown = true
	mu.Unlock()
	if _, err := client.Renew(ctx, later); err == nil {
		t.Fatal("unreachable server reported success")
	}
	if _, err := os.Stat(certFile + ".next"); err != nil {
		t.Fatal("pending certificate removed on a server error", err)
	}
	mu.Lock()
	serverDown = false
	mu.Unlock()
	// The next check finds ".next" accepted by the server and promotes it.
	if state, err := client.Renew(ctx, later); err != nil || state != RenewRecovered {
		t.Fatal("lost enrollment not recovered", state, err)
	}
	if _, err := client.Poll(ctx); err != nil {
		t.Fatal("client unusable after recovery", err)
	}
	onDisk, _ := os.ReadFile(certFile)
	if string(onDisk) == string(oldChain) || !client.NotAfter().After(oldAfter.Add(-time.Second)) {
		t.Fatal("certificate file not replaced")
	}
	if left := time.Until(client.NotAfter()); left > 24*time.Hour {
		t.Fatal("long certificate from an old server", left)
	}
	mu.Lock()
	oldServer = false
	mu.Unlock()
	// A regular renewal later rotates again and leaves no ".next".
	if state, err := client.Renew(ctx, time.Now().Add(20*time.Hour)); err != nil || state != RenewDone {
		t.Fatal("second renewal", state, err)
	}
	if _, err := os.Stat(certFile + ".next"); !os.IsNotExist(err) {
		t.Fatal("pending certificate left behind")
	}
	if _, err := client.Poll(ctx); err != nil {
		t.Fatal("client unusable after renewal", err)
	}
	// From now on the certificate lasts 30 days and is renewed every day.
	if left := time.Until(client.NotAfter()); left < 29*24*time.Hour || left > 30*24*time.Hour {
		t.Fatal("computer may be off for", left)
	}
	if state, err := client.Renew(ctx, time.Now().Add(23*time.Hour)); err != nil || state != RenewNotDue {
		t.Fatal("renewed twice a day", state, err)
	}
	if state, err := client.Renew(ctx, time.Now().Add(25*time.Hour)); err != nil || state != RenewDone {
		t.Fatal("daily renewal", state, err)
	}
	// The agent restarts with the certificate it renewed.
	restarted, e := New(cfg)
	must(e)
	defer restarted.Close()
	if _, err := restarted.Poll(ctx); err != nil {
		t.Fatal("client unusable after a restart", err)
	}
	// A stale ".next" the server does not accept is removed.
	must(os.WriteFile(certFile+".next", oldChain, 0o600))
	if state, err := client.Renew(ctx, time.Now()); err != nil || state != RenewNotDue {
		t.Fatal("stale pending certificate", state, err)
	}
	if _, err := os.Stat(certFile + ".next"); !os.IsNotExist(err) {
		t.Fatal("stale pending certificate kept")
	}
}
