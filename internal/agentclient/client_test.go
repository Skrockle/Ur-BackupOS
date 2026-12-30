package agentclient

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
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
	"sync/atomic"
	"testing"
	"time"
	"ur-backupos/internal/agentwire"
	"ur-backupos/internal/pki"
	"ur-backupos/internal/secrets"
)

func TestEncryptedAgentClientMTLSBindingsRedirectAndClose(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("private PKI unqualified")
	}
	base := t.TempDir()
	keys := filepath.Join(base, "keys")
	ca := filepath.Join(base, "ca")
	request := filepath.Join(base, "request")
	issued := filepath.Join(base, "issued")
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	must(secrets.InitializeIdentity(keys))
	identity, recipient := filepath.Join(keys, "identity.txt"), filepath.Join(keys, "recipient.txt")
	must(pki.InitializeAuthority(ca, recipient))
	must(pki.CreateRequest(request, recipient))
	must(pki.Issue(ca, identity, filepath.Join(request, "request.pem"), issued))
	caFile := filepath.Join(ca, "ca.pem")
	public, e := os.ReadFile(caFile)
	must(e)
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(public) {
		t.Fatal("client CA fixture invalid")
	}
	offer := agentwire.Offer{ProtocolVersion: agentwire.OfferVersion, JobID: "job", ExecutionID: strings.Repeat("a", 32), PolicyID: "daily", SourceID: "source", RepositoryID: "repo", Operation: "backup", LeaseUntil: time.Now().Add(time.Minute).UTC()}
	var mode, calls atomic.Int32
	started, stopped := make(chan struct{}), make(chan struct{})
	front := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 {
			t.Error("missing verified mTLS")
		}
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Error("unexpected authority header")
		}
		if r.URL.Path == "/api/v1/agent/status" {
			data, e := io.ReadAll(io.LimitReader(r.Body, agentwire.MaxStatusBytes+1))
			if e != nil {
				t.Error(e)
			}
			if _, e = agentwire.DecodeStatus(data); e != nil {
				t.Error("invalid client status")
			}
			w.WriteHeader(204)
			return
		}
		if r.URL.Path == "/api/v1/agent/grant" {
			data, e := io.ReadAll(io.LimitReader(r.Body, agentwire.MaxGrantRequestBytes+1))
			if e != nil {
				t.Error(e)
			}
			request, e := agentwire.DecodeGrantRequest(data)
			if e != nil || request.JobID != offer.JobID || request.ExecutionID != offer.ExecutionID || bytes.Contains(data, []byte("recipient")) {
				t.Error("invalid client grant request")
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(agentwire.GrantResponse{Format: 1, Envelope: []byte("sealed-envelope")})
			return
		}
		if strings.HasPrefix(r.URL.Path, "/rest/") {
			if r.URL.Path == "/rest/v1/repositories/repo/snapshots/" {
				w.Header().Set("Location", "/redirect-target")
				w.WriteHeader(302)
				return
			}
			if r.URL.Path != "/rest/v1/repositories/repo/config" || r.Header.Get("Forwarded") != "" || r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("Range") != "bytes=0-1" || r.Header.Get("X-Urbackupos-Execution") != offer.ExecutionID {
				t.Error("unexpected repository request", r.URL.Path)
			}
			w.Write([]byte("object"))
			return
		}
		if r.URL.Path != "/api/v1/agent/offers" {
			t.Error("unexpected controller path")
		}
		if r.UserAgent() != userAgent {
			t.Error("request without the version of the agent")
		}
		switch mode.Load() {
		case 1:
			foreign := offer
			foreign.SourceID = "foreign"
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode([]agentwire.Offer{foreign})
		case 2:
			w.Header().Set("Location", "/redirect-target")
			w.WriteHeader(302)
		case 3:
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(strings.Repeat(" ", agentwire.MaxOffersBytes+1)))
		case 4:
			close(started)
			<-r.Context().Done()
			close(stopped)
		default:
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode([]agentwire.Offer{offer})
		}
	}))
	front.Config.ErrorLog = log.New(io.Discard, "", 0)
	front.TLS = &tls.Config{MinVersion: tls.VersionTLS13, ClientCAs: roots, ClientAuth: tls.RequireAndVerifyClientCert, NextProtos: []string{"http/1.1"}}
	front.StartTLS()
	defer front.Close()
	serverCA := filepath.Join(base, "server-ca.pem")
	must(os.WriteFile(serverCA, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: front.Certificate().Raw}), 0o600))
	cfg := Config{ControllerURL: front.URL, ServerCAFile: serverCA, ClientCAFile: caFile, RequestDirectory: request, IdentityFile: identity, CertificateFile: filepath.Join(issued, "certificate.pem"), Binding: agentwire.Binding{SourceID: "source", RepositoryID: "repo", PolicyIDs: []string{"daily"}}}
	client, e := New(cfg)
	must(e)
	defer client.Close()
	offers, e := client.Poll(context.Background())
	must(e)
	if len(offers) != 1 || offers[0].ExecutionID != offer.ExecutionID {
		t.Fatal("bound offer not delivered")
	}
	status := agentwire.Status{ProtocolVersion: 1, JobID: offer.JobID, ExecutionID: offer.ExecutionID, Sequence: 1, Phase: "uploading"}
	must(client.Report(context.Background(), offer, status))
	// A run is longer than the lease it was offered with; its end still counts.
	finished := offer
	finished.LeaseUntil = time.Now().Add(-time.Hour).UTC()
	must(client.Report(context.Background(), finished, status))
	// The grant request names only the offered execution; the bounded envelope
	// is returned unopened. A foreign offer never reaches the network.
	envelope, e := client.Grant(context.Background(), offer)
	if e != nil || string(envelope) != "sealed-envelope" {
		t.Fatal("bound grant envelope not delivered", e)
	}
	foreignOffer := offer
	foreignOffer.SourceID = "foreign"
	beforeForeign := calls.Load()
	if _, e = client.Grant(context.Background(), foreignOffer); e == nil || calls.Load() != beforeForeign {
		t.Fatal("foreign offer requested a grant")
	}
	// The repository handler reaches only the bound repository and hands no
	// local header, query or redirect on.
	object := func(target string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", target, nil)
		for _, name := range []string{"Authorization", "Cookie", "Forwarded", "X-Forwarded-For", "X-Urbackupos-Execution"} {
			r.Header.Set(name, "local")
		}
		r.Header.Set("Range", "bytes=0-1")
		w := httptest.NewRecorder()
		client.Repository(offer.ExecutionID).ServeHTTP(w, r)
		return w
	}
	if w := object("/config"); w.Code != 200 || w.Body.String() != "object" {
		t.Fatal("bound repository object not delivered", w.Code)
	}
	if w := object("/snapshots/"); w.Code != 502 || w.Header().Get("Location") != "" {
		t.Fatal("repository redirect passed on", w.Code)
	}
	beforeQuery := calls.Load()
	if w := object("/config?create=true"); w.Code != 404 || calls.Load() != beforeQuery {
		t.Fatal("ambiguous repository request sent", w.Code)
	}
	// The public API shares the actual encrypted-PKI mTLS transport, caps
	// concurrent monitors, and releases slots after caller cancellation.
	watchParent, cancelWatches := context.WithCancel(context.Background())
	defer cancelWatches()
	var watches []*Watch
	for range 8 {
		watch, err := client.Watch(watchParent, offer, time.Minute)
		must(err)
		watches = append(watches, watch)
		t.Cleanup(watch.Close)
	}
	beforeLimit := calls.Load()
	if extra, err := client.Watch(watchParent, offer, time.Minute); err == nil {
		extra.Close()
		t.Fatal("watcher capacity exceeded")
	}
	if calls.Load() != beforeLimit {
		t.Fatal("over-limit monitor reached network")
	}
	cancelWatches()
	for _, watch := range watches {
		watch.Close()
	}
	other, err := New(cfg)
	must(err)
	defer other.Close()
	watch, err := other.Watch(context.Background(), offer, time.Minute)
	must(err)
	defer watch.Close()
	other.Close()
	select {
	case <-watch.Context().Done():
	case <-time.After(time.Second):
		t.Fatal("client close left monitor active")
	}
	before := calls.Load()
	wrong := status
	wrong.JobID = "foreign"
	if client.Report(context.Background(), offer, wrong) == nil || calls.Load() != before {
		t.Fatal("mismatched status sent")
	}
	for _, value := range []int32{1, 2, 3} {
		mode.Store(value)
		before = calls.Load()
		if _, e = client.Poll(context.Background()); e == nil {
			t.Fatal("unsafe controller response accepted", value)
		}
		if calls.Load() != before+1 {
			t.Fatal("redirect/retry escaped request budget")
		}
	}
	mode.Store(4)
	done := make(chan error, 1)
	go func() { _, e := client.Poll(context.Background()); done <- e }()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("client poll did not reach controller")
	}
	client.Close()
	select {
	case e := <-done:
		if e == nil {
			t.Fatal("closed client reported success")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("close did not cancel poll")
	}
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("controller did not observe cancel")
	}
	if _, e = client.Poll(context.Background()); e == nil {
		t.Fatal("closed client reused")
	}
	if w := object("/config"); w.Code != 502 {
		t.Fatal("closed client still reaches the repository", w.Code)
	}
	bad := cfg
	bad.ControllerURL = "https://user:password@localhost/"
	if candidate, e := New(bad); e == nil {
		candidate.Close()
		t.Fatal("URL credentials allowed")
	}
	wrongRoots := cfg
	wrongRoots.ServerCAFile = caFile
	untrusted, e := New(wrongRoots)
	must(e)
	defer untrusted.Close()
	if _, e = untrusted.Poll(context.Background()); e == nil {
		t.Fatal("wrong server CA accepted")
	}
}
