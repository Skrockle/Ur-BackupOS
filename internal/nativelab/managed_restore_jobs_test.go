//go:build linux && amd64

package nativelab

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
	"ur-backupos/internal/server"
	"ur-backupos/internal/state"
)

func TestNativeServerOwnsPinnedLiteralRestoreWithoutSource(t *testing.T) {
	f := sourceAdapterFixtureOptions(t, false, true, true, true)
	ctx := context.Background()
	source := f.config.Bindings[0].SourcePath
	original, err := manifest(source)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.store.Enqueue(ctx, state.Job{ID: "server-restore-point", PolicyID: "lab-daily"}); err != nil {
		t.Fatal(err)
	}
	stop := runQualifiedNativeRunner(t, f.store, f.adapter)
	awaitNativeJob(t, f.store, "server-restore-point", "succeeded")
	stop()
	inventory, err := f.store.Inventory(ctx)
	if err != nil || len(inventory) != 1 {
		t.Fatal("point inventory", err)
	}
	point := inventory[0]
	destination := f.config.RestoreDestinations[0]
	if err := f.adapter.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(source, filepath.Join(f.lab.root, "original-unavailable")); err != nil {
		t.Fatal(err)
	}
	cfg, roots, admin := managedJobServerConfig(t, f)
	cfg.LocalJobs.Restores = &server.LocalRestores{Automatic: true, LiteralV2: true, Destinations: []server.LocalRestoreDestination{{Registry: filepath.Join(f.lab.root, "restore-bindings"), DestinationID: destination.ID(), PolicyID: destination.PolicyID()}}}
	frontend, err := server.New(cfg)
	if err != nil {
		t.Fatal("source-independent restore server open", err)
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
	shutdown := func() {
		if stopped {
			return
		}
		stopped = true
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error("restore server shutdown", err)
			}
		case <-time.After(12 * time.Second):
			t.Error("restore server did not join")
			frontend.Close()
		}
	}
	t.Cleanup(shutdown)
	transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, Certificates: []tls.Certificate{admin.certificate}, MinVersion: tls.VersionTLS13}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 10 * time.Second}
	origin := "https://" + listener.Addr().String()
	post := func(path, body string, want int) []byte {
		t.Helper()
		request, err := http.NewRequest("POST", origin+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Content-Type", "application/json")
		response, err := client.Do(request)
		if err != nil {
			t.Fatal("restore command mTLS", err)
		}
		raw, readErr := io.ReadAll(io.LimitReader(response.Body, 8192))
		response.Body.Close()
		if readErr != nil || response.StatusCode != want {
			t.Fatalf("restore command %s status %d want %d", path, response.StatusCode, want)
		}
		if response.Header.Get("Cache-Control") != "no-store" {
			t.Fatal("cacheable restore response")
		}
		return raw
	}
	rawPreview := post("/api/v1/restores/preview", `{"point_job_id":"server-restore-point","destination_id":"restore-volume","paths":["small"]}`, 200)
	var preview state.RestorePreview
	if json.Unmarshal(rawPreview, &preview) != nil || preview.PointJobID != point.ID || preview.DestinationID != destination.ID() || !reflect.DeepEqual(preview.Paths, []string{"small"}) {
		t.Fatal("restore API preview changed selection")
	}
	parentEntries, err := os.ReadDir(filepath.Join(f.lab.root, "restore-parent"))
	if err != nil || len(parentEntries) != 0 {
		t.Fatal("preview created target")
	}
	for range 2 {
		post("/api/v1/restores", `{"id":"server-selected","point_job_id":"server-restore-point","destination_id":"restore-volume","paths":["small"]}`, 202)
	}
	completed := false
	until := time.Now().Add(60 * time.Second)
	for time.Now().Before(until) {
		response, err := client.Get(origin + "/api/v1/jobs/server-selected")
		if err != nil {
			t.Fatal("restore status TLS", err)
		}
		raw, readErr := io.ReadAll(io.LimitReader(response.Body, 8192))
		response.Body.Close()
		var job state.Job
		if readErr != nil || response.StatusCode != 200 || json.Unmarshal(raw, &job) != nil {
			t.Fatal("restore status unavailable")
		}
		if job.State == "succeeded" {
			completed = true
			break
		}
		if job.State == "failed" {
			t.Fatal("managed restore failed")
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !completed {
		t.Fatal("managed restore did not commit")
	}
	response, err := client.Get(origin + "/readyz")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != 503 {
		t.Fatal("restore qualification granted product readiness")
	}
	shutdown()
	store, err := state.Open(ctx, cfg.StateDir)
	if err != nil {
		t.Fatal("server retained state after join", err)
	}
	inventory, err = store.Inventory(ctx)
	if err != nil {
		store.Close()
		t.Fatal(err)
	}
	var restored state.Claim
	for _, job := range inventory {
		if job.ID == "server-selected" {
			restored = job
		}
	}
	if restored.State != "succeeded" || restored.Attempt != 1 || restored.ExecutionID == "" {
		store.Close()
		t.Fatal("restore commit missing")
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	want := map[string]fileProof{}
	for name, proof := range original {
		if name == "small" || strings.HasPrefix(name, "small/") {
			want[name] = proof
		}
	}
	if len(want) == 0 {
		t.Fatal("empty expected fixture")
	}
	got, err := manifest(filepath.Join(f.lab.root, "restore-parent", "restore-"+restored.ExecutionID))
	if err != nil || !reflect.DeepEqual(want, got) {
		t.Fatal("managed selected restore differs", err)
	}
	reopened, err := server.New(cfg)
	if err != nil {
		t.Fatal("restore history restart rejected", err)
	}
	restartListener, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		reopened.Close()
		t.Fatal(err)
	}
	restartCtx, restartCancel := context.WithCancel(ctx)
	restartDone := make(chan error, 1)
	go func() { restartDone <- reopened.Serve(restartCtx, restartListener) }()
	defer func() {
		restartCancel()
		select {
		case err := <-restartDone:
			if err != nil {
				t.Error("history recovery server shutdown", err)
			}
		case <-time.After(12 * time.Second):
			t.Error("history recovery server did not join")
			reopened.Close()
		}
	}()
	response, err = client.Get("https://" + restartListener.Addr().String() + "/api/v1/jobs/server-selected")
	if err != nil {
		t.Fatal("history inventory barrier failed", err)
	}
	raw, readErr := io.ReadAll(io.LimitReader(response.Body, 8192))
	response.Body.Close()
	var historical state.Job
	if readErr != nil || response.StatusCode != 200 || json.Unmarshal(raw, &historical) != nil || historical.State != "succeeded" {
		t.Fatal("recovery changed committed restore")
	}
	t.Logf("actual mTLS preview/create/retry and pinned server Runner/Vault/literal restore without original source, mTLS status, independent %d-entry content/metadata comparison, one attempt, joined store and history reopen; readiness remains blocked", len(got))
}
