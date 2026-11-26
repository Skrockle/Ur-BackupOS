//go:build linux && amd64

package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"ur-backupos/internal/pki"
	"ur-backupos/internal/secrets"
	"ur-backupos/internal/testsupport"
)

func TestAgentLifecycleChild(t *testing.T) {
	if len(os.Args) < 2 || os.Args[len(os.Args)-2] != "--agent-lifecycle-child" {
		return
	}
	os.Args = []string{os.Args[0], "--config", os.Args[len(os.Args)-1]}
	main()
	os.Exit(0)
}

func TestAgentLifecycleReconnectsAndStopsCleanly(t *testing.T) {
	root := testsupport.TempDir(t)
	keys := filepath.Join(root, "keys")
	ca := filepath.Join(root, "ca")
	request := filepath.Join(root, "request")
	issued := filepath.Join(root, "issued")
	recipient := filepath.Join(keys, "recipient.txt")
	identity := filepath.Join(keys, "identity.txt")
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	must(secrets.InitializeIdentity(keys))
	must(pki.InitializeAuthority(ca, recipient))
	must(pki.CreateRequest(request, recipient))
	must(pki.Issue(ca, identity, filepath.Join(request, "request.pem"), issued))
	public, e := os.ReadFile(filepath.Join(ca, "ca.pem"))
	must(e)
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(public) {
		t.Fatal("invalid fixture CA")
	}
	var polls atomic.Int32
	started := make(chan int32, 16)
	canceled := make(chan int32, 4)
	endedFailure := make(chan time.Time, 1)
	startedRetry := make(chan time.Time, 1)
	fixtureDone := make(chan struct{})
	front := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil || r.TLS.Version != tls.VersionTLS13 || len(r.TLS.VerifiedChains) == 0 || r.URL.RequestURI() != "/api/v1/agent/offers" || r.Method != "GET" {
			t.Error("unexpected agent request")
			w.WriteHeader(403)
			return
		}
		n := polls.Add(1)
		select {
		case started <- n:
		default:
			t.Error("too many fixture requests")
		}
		switch n {
		case 1:
			// Suppress automatic retry on a stale reused connection: the
			// first request is on a new connection and must poll again.
			timer := time.NewTimer(1250 * time.Millisecond)
			defer timer.Stop()
			select {
			case <-timer.C:
			case <-fixtureDone:
				return
			}
			con, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			endedFailure <- time.Now()
			_ = con.Close()
		case 2, 4:
			if n == 2 {
				startedRetry <- time.Now()
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte("[]"))
		case 3, 5:
			select {
			case <-r.Context().Done():
				canceled <- n
			case <-fixtureDone:
			}
		default:
			t.Error("unexpected poll count")
			w.WriteHeader(503)
		}
	}))
	front.TLS = &tls.Config{MinVersion: tls.VersionTLS13, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: roots}
	front.StartTLS()
	defer front.Close()
	defer close(fixtureDone)
	must(os.WriteFile(filepath.Join(root, "server-ca.pem"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: front.Certificate().Raw}), 0600))
	var config agentConfig
	must(json.Unmarshal([]byte(configContent(root)), &config))
	config.ControllerURL = front.URL
	config.ClientCAFile = filepath.Join(ca, "ca.pem")
	config.RequestDirectory = request
	config.IdentityFile = identity
	config.CertificateFile = filepath.Join(issued, "certificate.pem")
	config.GrantIdentityFile = identity
	config.PollMillis = 1000
	raw, e := json.Marshal(config)
	must(e)
	valid := writeConfig(t, string(raw))
	invalid := writeConfig(t, string(raw))
	must(os.Chmod(invalid, 0644))
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	start := func(path string) (*exec.Cmd, *bytes.Buffer, chan error) {
		t.Helper()
		executable := os.Getenv("URBACKUPOS_AGENT_LIFECYCLE_BIN")
		var cmd *exec.Cmd
		if executable == "" {
			cmd = exec.CommandContext(ctx, os.Args[0], "-test.run=^TestAgentLifecycleChild$", "--", "--agent-lifecycle-child", path)
		} else {
			cmd = exec.CommandContext(ctx, executable, "--config", path)
		}
		log := new(bytes.Buffer)
		cmd.Stdout, cmd.Stderr = log, log
		must(cmd.Start())
		done := make(chan error, 1)
		go func() { done <- cmd.Wait(); close(done) }()
		return cmd, log, done
	}
	read := func(ch <-chan int32, want int32) {
		t.Helper()
		select {
		case got := <-ch:
			if got != want {
				t.Fatalf("wanted poll %d, got %d", want, got)
			}
		case <-time.After(6 * time.Second):
			t.Fatalf("poll %d did not arrive", want)
		}
	}
	wait := func(done <-chan error) error {
		t.Helper()
		select {
		case e := <-done:
			return e
		case <-time.After(5 * time.Second):
			t.Fatal("agent process did not end")
			return nil
		}
	}
	if _, log, done := start(invalid); wait(done) == nil || !strings.Contains(log.String(), "invalid private agent configuration") || polls.Load() != 0 {
		t.Fatal("weak private-config rights did not prevent agent startup")
	}
	for i := int32(0); i < 2; i++ {
		cmd, log, done := start(valid)
		t.Cleanup(func() {
			_ = cmd.Process.Kill()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Error("agent fixture process did not join")
			}
		})
		if i == 0 {
			read(started, 1)
		}
		read(started, 2+2*i)
		read(started, 3+2*i)
		must(cmd.Process.Signal(syscall.SIGTERM))
		read(canceled, 3+2*i)
		if e := wait(done); e != nil {
			t.Fatalf("requested poll cancellation was reported as process failure: %v (%s)", e, log.String())
		}
		if log.Len() != 0 {
			t.Fatalf("normal stop logged a diagnostic: %q", log.String())
		}
	}
	select {
	case at := <-endedFailure:
		select {
		case retry := <-startedRetry:
			elapsed := retry.Sub(at)
			if elapsed < time.Second {
				t.Fatalf("poll retried before its one-second post-failure pause: %s", elapsed)
			}
			t.Logf("reconnect pause after connection loss: %s", elapsed)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if n := polls.Load(); n != 5 {
		t.Fatalf("expected five verified poll invocations; got %d", n)
	}
}
