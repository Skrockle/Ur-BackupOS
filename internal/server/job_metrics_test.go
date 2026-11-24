package server

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/state"
	"ur-backupos/internal/testsupport"
)

func TestJobMetricsPublishPersistedCountsAfterControllerReopen(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("native state unavailable")
	}
	cfg, ca, status, metrics := fixture(t)
	cfg.StateDir = filepath.Join(testsupport.TempDir(t), "controller")
	ctx := context.Background()
	st, err := state.Initialize(ctx, cfg.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(st.CreateSource(ctx, state.Source{ID: "private-source-marker", Kind: "linux"}))
	must(st.CreateTarget(ctx, state.Target{ID: "private-target-marker", Kind: "local"}))
	must(st.CreatePolicy(ctx, state.Policy{ID: "private-policy-marker", SourceID: "private-source-marker", TargetID: "private-target-marker"}))
	now := time.Now().UTC()
	must(st.Enqueue(ctx, state.Job{ID: "a-private-job", PolicyID: "private-policy-marker"}))
	first, e := st.ClaimNext(ctx, now, 1, time.Minute)
	must(e)
	must(st.Resolve(ctx, first, now, state.Outcome{JobID: first.ID, ExecutionID: first.ExecutionID, Status: state.Committed, Reference: "private-reference-marker", Quiescent: true}))
	must(st.Enqueue(ctx, state.Job{ID: "b-private-job", PolicyID: "private-policy-marker"}))
	_, e = st.ClaimNext(ctx, now, 1, time.Minute)
	must(e)
	must(st.Enqueue(ctx, state.Job{ID: "c-private-job", PolicyID: "private-policy-marker"}))
	must(st.Close())
	s, err := New(cfg)
	must(err)
	l, err := net.Listen("tcp", cfg.Listen)
	must(err)
	lifetime, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- s.Serve(lifetime, l); close(done) }()
	t.Cleanup(func() {
		cancel()
		select {
		case e := <-done:
			if e != nil {
				t.Error(e)
			}
		case <-time.After(6 * time.Second):
			t.Error("server did not join")
		}
	})
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(ca.certPEM) {
		t.Fatal("invalid fixture CA")
	}
	request := func(cert certificateFixture) (int, string) {
		t.Helper()
		tr := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert.cert}}}
		defer tr.CloseIdleConnections()
		res, e := (&http.Client{Transport: tr, Timeout: 2 * time.Second}).Get("https://" + l.Addr().String() + "/metrics")
		must(e)
		defer res.Body.Close()
		b, e := io.ReadAll(io.LimitReader(res.Body, 32<<10))
		must(e)
		return res.StatusCode, string(b)
	}
	if c, _ := request(status); c != 403 {
		t.Fatalf("status-only identity accessed job metrics: HTTP %d", c)
	}
	var report string
	timeout := time.After(1500 * time.Millisecond)
	for {
		c, b := request(metrics)
		if c != 200 {
			t.Fatalf("mTLS scrape returned %d", c)
		}
		report = b
		if strings.Contains(b, "urbackupos_jobs_snapshot_valid 1\n") {
			break
		}
		select {
		case <-timeout:
			t.Fatal("no valid job snapshot published through mTLS")
		case <-time.After(25 * time.Millisecond):
		}
	}
	for _, w := range []string{`urbackupos_job_state_count{state="queued"} 1`, `urbackupos_job_state_count{state="running"} 0`, `urbackupos_job_state_count{state="reconciling"} 1`, `urbackupos_job_state_count{state="succeeded"} 1`, `urbackupos_job_state_count{state="failed"} 0`, "urbackupos_metrics_snapshot_valid 0"} {
		if !strings.Contains(report, w+"\n") {
			t.Fatalf("missing real metric %q", w)
		}
	}
	for _, forbidden := range []string{"private-", "recovery_point_timestamp_seconds", "backup_last_success_timestamp_seconds"} {
		if strings.Contains(report, forbidden) {
			t.Fatalf("unexpected observable data %q", forbidden)
		}
	}
	cancel()
	select {
	case e := <-done:
		must(e)
	case <-time.After(6 * time.Second):
		t.Fatal("server did not stop")
	}
	reopened, e := state.Open(ctx, cfg.StateDir)
	must(e)
	defer reopened.Close()
	inv, e := reopened.Inventory(ctx)
	must(e)
	if len(inv) != 3 || inv[1].State != "reconciling" || inv[0].Reference != "private-reference-marker" {
		t.Fatal("scrape changed persistent jobs")
	}
}
