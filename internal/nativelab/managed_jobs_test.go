//go:build linux && amd64

package nativelab

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
	"ur-backupos/internal/access"
	"ur-backupos/internal/server"
	"ur-backupos/internal/state"
)

func TestNativeServerOwnsLocalSourceJobsAndRestore(t *testing.T) {
	f := newSourceAdapterFixture(t, false)
	checkJournal := startJournalMarkerCheck(t, f.lab.password)
	ctx := context.Background()
	source := f.config.Bindings[0].SourcePath
	want, err := manifest(source)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.store.Enqueue(ctx, state.Job{ID: "managed-source", PolicyID: f.config.Bindings[0].PolicyID}); err != nil {
		t.Fatal(err)
	}
	if err = f.adapter.Close(); err != nil {
		t.Fatal(err)
	}
	if err = f.store.Close(); err != nil {
		t.Fatal(err)
	}
	cfg, roots, admin, ca := managedJobServerConfigWithCA(t, f)
	scraper := issueNetworkCertificate(t, &ca, 9703, false)
	cred, err := access.VerifyClientCertificate(scraper.parsed, roots, nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	cfg.Clients = append(cfg.Clients, server.Client{Role: "metrics", Fingerprint: cred.Fingerprint()})
	// Reject trust material inside the source before any runner can start.
	unsafe := filepath.Join(source, "synthetic-unsafe-server-key.pem")
	keyBytes, err := os.ReadFile(cfg.KeyFile)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(unsafe, keyBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	bad := cfg
	bad.KeyFile = unsafe
	if candidate, err := server.New(bad); err == nil {
		candidate.Close()
		t.Fatal("local source exposed server trust")
	}
	if err = os.Remove(unsafe); err != nil {
		t.Fatal(err)
	}
	frontend, err := server.New(cfg)
	if err != nil {
		t.Fatal("managed local jobs constructor", err)
	}
	listener, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		frontend.Close()
		t.Fatal(err)
	}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- frontend.Serve(runCtx, listener) }()
	stopped := false
	stop := func() {
		if stopped {
			return
		}
		stopped = true
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error("managed job server shutdown", err)
			}
		case <-time.After(12 * time.Second):
			t.Error("managed job server did not stop")
			frontend.Close()
		}
	}
	t.Cleanup(stop)
	transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, Certificates: []tls.Certificate{admin.certificate}, MinVersion: tls.VersionTLS13}, MaxConnsPerHost: 1}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 10 * time.Second}
	origin := "https://" + listener.Addr().String()
	until := time.Now().Add(60 * time.Second)
	completed := false
	for time.Now().Before(until) {
		response, err := client.Get(origin + "/api/v1/jobs/managed-source")
		if err != nil {
			t.Fatal("managed source job mTLS request failed", err)
		}
		raw, err := io.ReadAll(io.LimitReader(response.Body, 8192))
		response.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		var job state.Job
		if response.StatusCode != 200 || json.Unmarshal(raw, &job) != nil {
			t.Fatal("managed job status unavailable")
		}
		if job.State == "succeeded" {
			completed = true
			break
		}
		if job.State == "failed" {
			t.Fatal("managed source job failed")
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !completed {
		t.Fatal("managed source job did not complete")
	}
	scraperTransport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, Certificates: []tls.Certificate{scraper.certificate}, MinVersion: tls.VersionTLS13}, MaxConnsPerHost: 1}
	defer scraperTransport.CloseIdleConnections()
	scraperClient := &http.Client{Transport: scraperTransport, Timeout: 3 * time.Second}
	sampled := false
	for until := time.Now().Add(12 * time.Second); time.Now().Before(until); {
		res, err := scraperClient.Get(origin + "/metrics")
		if err != nil {
			t.Fatal("metrics TLS request failed", err)
		}
		raw, err := io.ReadAll(io.LimitReader(res.Body, 16<<10))
		res.Body.Close()
		if res.StatusCode != 200 || err != nil {
			t.Fatal("job metrics unavailable", res.StatusCode, err)
		}
		text := string(raw)
		if strings.Contains(text, `urbackupos_job_state_count{state="succeeded"} 1`+"\n") && strings.Contains(text, "urbackupos_jobs_snapshot_valid 1\n") {
			if strings.Contains(text, "managed-source") || strings.Contains(text, "backup_last_success_timestamp_seconds") {
				t.Fatal("job metrics leaked identifiers or invented a completion time")
			}
			sampled = true
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	if !sampled {
		t.Fatal("persisted native commit was not observed in metrics")
	}
	t.Log("mTLS metrics observed the persisted native success without a job ID or invented timestamp")
	response, err := client.Get(origin + "/readyz")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != 503 {
		t.Fatal("local runner incorrectly granted product readiness")
	}
	stop()
	controller, err := state.Open(ctx, cfg.StateDir)
	if err != nil {
		t.Fatal("server did not release shared store after owner join", err)
	}
	defer controller.Close()
	inventory, err := controller.Inventory(ctx)
	if err != nil || len(inventory) != 1 || inventory[0].State != "succeeded" || len(inventory[0].Reference) != 64 {
		t.Fatal("managed server lost native commit", err)
	}
	if err = os.Rename(source, filepath.Join(f.lab.root, "original-unavailable")); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(f.lab.root, "managed-jobs-restore")
	f.lab.run(t, 0, "restore", inventory[0].Reference+":"+source, "--target", target, "--verify", "--overwrite", "never")
	got, err := manifest(target)
	if err != nil || !reflect.DeepEqual(want, got) {
		t.Fatal("managed source restore differs", err)
	}
	checkJournal()
	t.Logf("actual mTLS server owned local source Runner/Vault/commit; status read over TLS, readiness held, clean owner/store join and isolated restore (%d entries)", len(got))
}

func managedJobServerConfig(t *testing.T, f adapterFixture) (server.Config, *x509.CertPool, networkCertificate) {
	cfg, roots, admin, _ := managedJobServerConfigWithCA(t, f)
	return cfg, roots, admin
}
func managedJobServerConfigWithCA(t *testing.T, f adapterFixture) (server.Config, *x509.CertPool, networkCertificate, networkCertificate) {
	t.Helper()
	ca := issueNetworkCertificate(t, nil, 9700, false)
	certificate := issueNetworkCertificate(t, &ca, 9701, true)
	admin := issueNetworkCertificate(t, &ca, 9702, false)
	roots := x509.NewCertPool()
	roots.AddCert(ca.parsed)
	credential, err := access.VerifyClientCertificate(admin.parsed, roots, nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	write := func(name string, data []byte) string {
		t.Helper()
		p := filepath.Join(f.lab.root, name)
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	cfg := server.Config{Listen: "127.0.0.1:0", CertificateFile: write("managed-jobs.crt", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certificate.parsed.Raw})), KeyFile: write("managed-jobs.key", certificate.pem), ClientCAFile: write("managed-jobs-ca.crt", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ca.parsed.Raw})), StateDir: filepath.Join(f.lab.root, "controller"), ManagedIdentities: true, Clients: []server.Client{{ID: "admin", Role: "administrator", Fingerprint: credential.Fingerprint()}}, LocalJobs: &server.LocalJobs{Binary: f.config.Binary, RuntimeDirectory: f.config.RuntimeDirectory, VaultIdentity: f.config.VaultIdentity, Bindings: f.config.Bindings, SourceProcess: f.config.SourceProcess, Workers: 1, OperationMillis: 60000, LeaseMillis: 2000, RecoveryMillis: 10000}}
	return cfg, roots, admin, ca
}

func TestNativeServerStopsOnUnconfirmedSourceProcess(t *testing.T) {
	f := newSourceAdapterFixture(t, true)
	ctx := context.Background()
	if err := f.store.Enqueue(ctx, state.Job{ID: "managed-uncertain", PolicyID: f.config.Bindings[0].PolicyID}); err != nil {
		t.Fatal(err)
	}
	if err := f.adapter.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	cfg, _, _ := managedJobServerConfig(t, f)
	frontend, err := server.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		frontend.Close()
		t.Fatal(err)
	}
	runCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- frontend.Serve(runCtx, listener) }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("uncertain native owner hidden")
		}
	case <-runCtx.Done():
		frontend.Close()
		t.Fatal("server failed to supervise uncertain native owner")
	}
	if runCtx.Err() != nil {
		t.Fatal("server required external cancellation")
	}
	controller, err := state.Open(ctx, cfg.StateDir)
	if err != nil {
		t.Fatal("uncertain callbacks not joined", err)
	}
	defer controller.Close()
	inventory, err := controller.Inventory(ctx)
	if err != nil || len(inventory) != 1 || inventory[0].State != "reconciling" || inventory[0].Attempt != 1 || inventory[0].Reference != "" {
		t.Fatal("uncertain execution was retried or succeeded", err)
	}
	t.Log("actual missing private receipt stopped server without external cancellation; one attempt, reconciling, no success reference, shared store released after callback join")
}
