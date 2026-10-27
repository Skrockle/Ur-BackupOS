package server

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"ur-backupos/internal/state"
)

func TestDirectJobAPIEnforcesCertificateRoleAndEveryRepository(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("state platform unqualified")
	}
	cfg, ca, status, metrics := fixture(t)
	cfg.StateDir = filepath.Join(t.TempDir(), "state")
	ctx := context.Background()
	s, err := state.Initialize(ctx, cfg.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, err := range []error{
		s.CreateSource(ctx, state.Source{ID: "owned", Kind: "linux"}), s.CreateSource(ctx, state.Source{ID: "foreign", Kind: "qnap"}),
		s.CreateTarget(ctx, state.Target{ID: "local", Kind: "local"}), s.CreateTarget(ctx, state.Target{ID: "usb", Kind: "usb"}), s.CreateTarget(ctx, state.Target{ID: "foreign", Kind: "local"}),
		s.CreatePolicy(ctx, state.Policy{ID: "owned", SourceID: "owned", TargetID: "local"}), s.CreatePolicy(ctx, state.Policy{ID: "foreign-source", SourceID: "foreign", TargetID: "local"}), s.CreatePolicy(ctx, state.Policy{ID: "foreign-repository", SourceID: "owned", TargetID: "foreign"}),
		s.Enqueue(ctx, state.Job{ID: "owned", PolicyID: "owned"}), s.Enqueue(ctx, state.Job{ID: "archive", PolicyID: "owned", Kind: "archive", ArchiveTargetID: "usb"}), s.Enqueue(ctx, state.Job{ID: "foreign-source", PolicyID: "foreign-source"}), s.Enqueue(ctx, state.Job{ID: "foreign-repository", PolicyID: "foreign-repository"}),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	type testIdentity struct {
		cert certificateFixture
		want []int
	}
	identities := []testIdentity{{status, []int{404, 404, 404, 404, 404}}, {metrics, []int{403, 403, 403, 403, 403}}}
	for n, binding := range []Client{
		{ID: "admin", Role: "administrator"},
		{ID: "partial", Role: "backupoperator", SourceIDs: []string{"owned"}, RepositoryIDs: []string{"local"}},
		{ID: "operator", Role: "backupoperator", SourceIDs: []string{"owned"}, RepositoryIDs: []string{"local", "usb"}},
		{ID: "auditor", Role: "auditor", SourceIDs: []string{"owned"}, RepositoryIDs: []string{"local", "usb"}},
	} {
		cert := issue(t, &ca, int64(10+n), x509.ExtKeyUsageClientAuth, false)
		binding.Fingerprint = fingerprint(cert)
		cfg.Clients = append(cfg.Clients, binding)
		want := []int{200, 200, 404, 404, 404}
		if n == 0 {
			want = []int{200, 200, 200, 200, 404}
		}
		if n == 1 {
			want = []int{200, 404, 404, 404, 404}
		}
		identities = append(identities, testIdentity{cert, want})
	}
	server, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	// Server bindings must not alias mutable caller-owned configuration slices.
	cfg.Clients[3].SourceIDs[0] = "foreign"
	cfg.Clients[3].RepositoryIDs[0] = "foreign"
	defer server.Close()
	listener, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		t.Fatal(err)
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- server.Serve(runCtx, listener) }()
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(ca.certPEM)
	for n, identity := range identities {
		transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, Certificates: []tls.Certificate{identity.cert.cert}, MinVersion: tls.VersionTLS13}}
		defer transport.CloseIdleConnections()
		client := &http.Client{Transport: transport, Timeout: time.Second}
		for i, job := range []string{"owned", "archive", "foreign-source", "foreign-repository", "absent"} {
			req, _ := http.NewRequest(http.MethodGet, "https://"+listener.Addr().String()+"/api/v1/jobs/"+job, nil)
			req.Header.Set("X-Role", "administrator")
			req.Header.Set("X-Source-ID", "owned")
			req.Header.Set("X-Repository-ID", "local")
			response, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(response.Body)
			response.Body.Close()
			if response.StatusCode != identity.want[i] {
				t.Fatalf("identity %d job %s: %d want %d %s", n, job, response.StatusCode, identity.want[i], body)
			}
			if response.StatusCode != 200 && strings.Contains(string(body), job) {
				t.Fatal("denial exposed object identity")
			}
			if response.Header.Get("Cache-Control") != "no-store" {
				t.Fatal("private job status cacheable")
			}
		}
	}
	cancel()
	if err = <-done; err != nil {
		t.Fatal(err)
	}
}

func TestInvalidHumanRoleBindingsNeverStart(t *testing.T) {
	for n, binding := range []Client{{Role: "administrator"}, {ID: "admin", Role: "administrator", SourceIDs: []string{"owned"}}, {ID: "operator", Role: "backupoperator"}, {ID: "auditor", Role: "auditor", SourceIDs: []string{"owned"}, RepositoryIDs: []string{"repo", "repo"}}} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			cfg, _, cert, _ := fixture(t)
			binding.Fingerprint = fingerprint(cert)
			cfg.Clients[0] = binding
			if server, err := New(cfg); err == nil {
				server.Close()
				t.Fatal("invalid private human binding accepted")
			}
		})
	}
}

func TestDuplicatePrincipalIDCannotHideDifferentCertificateRoles(t *testing.T) {
	cfg, _, _, _ := fixture(t)
	cfg.Clients[0].ID = "same-identity"
	cfg.Clients[1].ID = "same-identity"
	if server, err := New(cfg); err == nil {
		server.Close()
		t.Fatal("ambiguous identity accepted")
	}
}
