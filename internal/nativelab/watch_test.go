//go:build linux && amd64

package nativelab

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"ur-backupos/internal/agentclient"
	"ur-backupos/internal/agentwire"
	"ur-backupos/internal/pki"
	"ur-backupos/internal/secrets"
)

func metadataAgent(t *testing.T, l nativeLab, offer agentwire.Offer) (*agentclient.Client, func()) {
	t.Helper()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	keys, ca, request, issued := filepath.Join(l.root, "keys"), filepath.Join(l.root, "ca"), filepath.Join(l.root, "request"), filepath.Join(l.root, "issued")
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
		t.Fatal("invalid synthetic CA")
	}
	var unavailable atomic.Bool
	front := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 || r.Method != "GET" || r.URL.Path != "/api/v1/agent/offers" {
			t.Error("invalid watchdog mTLS request")
			w.WriteHeader(403)
			return
		}
		if unavailable.Load() {
			w.WriteHeader(503)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode([]agentwire.Offer{offer})
	}))
	front.TLS = &tls.Config{MinVersion: tls.VersionTLS13, ClientCAs: roots, ClientAuth: tls.RequireAndVerifyClientCert}
	front.StartTLS()
	t.Cleanup(front.Close)
	serverCA := filepath.Join(l.root, "server-ca.pem")
	must(os.WriteFile(serverCA, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: front.Certificate().Raw}), 0o600))
	client, e := agentclient.New(agentclient.Config{ControllerURL: front.URL, ServerCAFile: serverCA, ClientCAFile: caFile, RequestDirectory: request, IdentityFile: identity, CertificateFile: filepath.Join(issued, "certificate.pem"), Binding: agentwire.Binding{SourceID: "source", RepositoryID: "repo", PolicyIDs: []string{"daily"}}})
	must(e)
	t.Cleanup(client.Close)
	return client, func() { unavailable.Store(true) }
}

func TestNativeAgentWatchdogStopsUncommittedStream(t *testing.T) {
	l := newLab(t)
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	offer := agentwire.Offer{ProtocolVersion: agentwire.OfferVersion, JobID: "job", ExecutionID: strings.Repeat("a", 32), PolicyID: "daily", SourceID: "source", RepositoryID: "repo", Operation: "backup", LeaseUntil: time.Now().Add(time.Minute).UTC()}
	client, unavailable := metadataAgent(t, l, offer)
	source := filepath.Join(l.root, "source")
	must(os.WriteFile(filepath.Join(source, "approved.txt"), []byte("synthetic-known-healthy-backup"), 0o600))
	want, e := manifest(source)
	must(e)
	l.run(t, 0, "init", "--repository-version", "2")
	summary := l.backup(t)
	watch, e := client.Watch(context.Background(), offer, 30*time.Second)
	must(e)
	defer watch.Close()
	operation, cancel := context.WithCancel(watch.Context())
	// The real native backup holds an append lock while blocked on synthetic
	// stdin. Controller unavailability, rather than direct caller cancellation,
	// must terminate its process group and leave the prior point restorable.
	l.checkLockAbortWith(t, operation, cancel, unavailable)
	if watch.Context().Err() == nil {
		t.Fatal("native abort did not originate from watchdog")
	}
	l.run(t, 0, "check", "--read-data")
	must(os.Rename(source, filepath.Join(l.root, "source-hidden")))
	target := filepath.Join(l.root, "watchdog-restore")
	l.run(t, 0, "restore", summary.SnapshotID+":"+source, "--target", target, "--verify", "--overwrite", "never")
	got, e := manifest(target)
	if e != nil || !reflect.DeepEqual(want, got) {
		t.Fatal("watchdog interruption damaged previous restore point", e)
	}
	t.Log("encrypted-PKI mTLS controller loss stopped actual streaming backup; Wait completed, no new snapshot, previous point checked and restored")
}
