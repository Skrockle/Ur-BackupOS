//go:build linux && amd64

package nativelab

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"html"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"
	"ur-backupos/internal/server"
	"ur-backupos/internal/state"
)

func TestNativeServerOwnsPinnedLiteralRestoreWithoutSource(t *testing.T) {
	for _, mode := range []string{"api", "browser-form", "browser-catalog"} {
		t.Run(mode, func(t *testing.T) { nativeServerPinnedRestore(t, mode) })
	}
}
func nativeServerPinnedRestore(t *testing.T, mode string) {
	f := sourceAdapterFixtureCatalogOptions(t, false, true, true, true, mode == "browser-catalog")
	checkJournal := startJournalMarkerCheck(t, f.lab.password)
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
	cfg.LocalJobs.Restores = &server.LocalRestores{Automatic: true, LiteralV2: true, Catalogs: mode == "browser-catalog", Destinations: []server.LocalRestoreDestination{{Registry: filepath.Join(f.lab.root, "restore-bindings"), DestinationID: destination.ID(), PolicyID: destination.PolicyID()}}}
	listener, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Listen = listener.Addr().String()
	cfg.BrowserOrigin = "https://" + cfg.Listen
	frontend, err := server.New(cfg)
	if err != nil {
		listener.Close()
		t.Fatal("source-independent restore server open", err)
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
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: transport, Timeout: 10 * time.Second, Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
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
	restoreID := "server-selected"
	assertNoTarget := func() {
		t.Helper()
		entries, err := os.ReadDir(filepath.Join(f.lab.root, "restore-parent"))
		if err != nil || len(entries) != 0 {
			t.Fatal("preview created target")
		}
	}
	if mode == "api" {
		rawPreview := post("/api/v1/restores/preview", `{"point_job_id":"server-restore-point","destination_id":"restore-volume","paths":["small"]}`, 200)
		var preview state.RestorePreview
		if json.Unmarshal(rawPreview, &preview) != nil || preview.PointJobID != point.ID || preview.DestinationID != destination.ID() || !reflect.DeepEqual(preview.Paths, []string{"small"}) {
			t.Fatal("restore API preview changed selection")
		}
		assertNoTarget()
		for range 2 {
			post("/api/v1/restores", `{"id":"server-selected","point_job_id":"server-restore-point","destination_id":"restore-volume","paths":["small"]}`, 202)
		}

	} else {
		form := func(path string, values url.Values, want int) []byte {
			t.Helper()
			request, err := http.NewRequest("POST", origin+path, strings.NewReader(values.Encode()))
			if err != nil {
				t.Fatal(err)
			}
			request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			request.Header.Set("Origin", origin)
			response, err := client.Do(request)
			if err != nil {
				t.Fatal("native browser form TLS", err)
			}
			raw, readErr := io.ReadAll(io.LimitReader(response.Body, 64<<10))
			response.Body.Close()
			if readErr != nil || response.StatusCode != want {
				t.Fatalf("native browser form %s status %d want %d", path, response.StatusCode, want)
			}
			return raw
		}
		form("/admin/login", nil, 303)
		response, err := client.Get(origin + "/admin/restores/new")
		if err != nil {
			t.Fatal(err)
		}
		raw, readErr := io.ReadAll(io.LimitReader(response.Body, 64<<10))
		response.Body.Close()
		if readErr != nil || response.StatusCode != 200 {
			t.Fatal("native browser selection unavailable")
		}
		match := regexp.MustCompile(`name="id" value="([^"]+)"`).FindSubmatch(raw)
		if len(match) != 2 {
			t.Fatal("native browser draft ID missing")
		}
		restoreID = html.UnescapeString(string(match[1]))
		parsed, err := url.Parse(origin)
		if err != nil {
			t.Fatal(err)
		}
		csrf := ""
		for _, cookie := range jar.Cookies(parsed) {
			if cookie.Name == "__Host-urbackupos-csrf" {
				csrf = cookie.Value
			}
		}
		if csrf == "" {
			t.Fatal("native browser CSRF missing")
		}
		values := url.Values{"csrf": {csrf}, "id": {restoreID}, "point": {point.ID}, "destination": {destination.ID()}, "paths": {"small"}}
		if mode == "browser-catalog" {
			values.Set("paths", "")
			form("/admin/restores/catalog/load", values, 200)
			catalogID := "catalog-" + strings.TrimPrefix(restoreID, "restore-")
			browse := url.Values{"csrf": {csrf}, "id": {restoreID}, "point": {point.ID}, "destination": {destination.ID()}, "paths": {""}, "catalog": {catalogID}, "directory": {"."}, "at": {"0"}}
			available := false
			until := time.Now().Add(time.Minute)
			for time.Now().Before(until) {
				raw := form("/admin/restores/catalog/browse", browse, 200)
				if strings.Contains(string(raw), `data-catalog-status="available"`) {
					available = true
					break
				}
				time.Sleep(25 * time.Millisecond)
			}
			if !available {
				t.Fatal("native browser catalog did not complete")
			}
			browse.Set("add", "small")
			selected := form("/admin/restores/catalog/browse", browse, 200)
			if !strings.Contains(string(selected), `<code>small</code>`) || !strings.Contains(string(selected), `name="paths" value="small"`) {
				t.Fatal("native catalog selection missing")
			}
			browse.Del("add")
			browse.Set("paths", "small")
			browse.Set("open", "small")
			opened := form("/admin/restores/catalog/browse", browse, 200)
			if !strings.Contains(string(opened), `value="25"`) {
				t.Fatal("native catalog child pagination absent")
			}
			browse.Del("open")
			browse.Set("directory", "small")
			browse.Set("page", "25")
			form("/admin/restores/catalog/browse", browse, 200)
			browse.Del("page")
			browse.Set("at", "25")
			browse.Set("use", "1")
			prepared := form("/admin/restores/catalog/browse", browse, 200)
			if !strings.Contains(string(prepared), "small</textarea>") || !strings.Contains(string(prepared), restoreID) {
				t.Fatal("native catalog did not return selection to canonical preparation")
			}
			assertNoTarget()
			values.Set("paths", "small")
		}
		preview := form("/admin/restores/preview", values, 200)
		if !strings.Contains(string(preview), "Restorevorschau") {
			t.Fatal("native browser preview absent")
		}
		assertNoTarget()
		for range 2 {
			form("/admin/restores/create", values, 303)
		}
	}
	completed := false
	until := time.Now().Add(60 * time.Second)
	for time.Now().Before(until) {
		response, err := client.Get(origin + "/api/v1/jobs/" + restoreID)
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
	if mode == "browser-catalog" {
		catalogID := "catalog-" + strings.TrimPrefix(restoreID, "restore-")
		found := false
		for _, job := range inventory {
			if job.ID == catalogID {
				found = job.Kind == state.CatalogJob && job.State == "succeeded" && job.Attempt == 1
			}
		}
		if !found || len(inventory) != 3 {
			t.Fatal("native browser catalog was duplicated or not committed")
		}
	}
	var restored state.Claim
	for _, job := range inventory {
		if job.ID == restoreID {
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
	response, err = client.Get("https://" + restartListener.Addr().String() + "/api/v1/jobs/" + restoreID)
	if err != nil {
		t.Fatal("history inventory barrier failed", err)
	}
	raw, readErr := io.ReadAll(io.LimitReader(response.Body, 8192))
	response.Body.Close()
	var historical state.Job
	if readErr != nil || response.StatusCode != 200 || json.Unmarshal(raw, &historical) != nil || historical.State != "succeeded" {
		t.Fatal("recovery changed committed restore")
	}
	checkJournal()
	t.Logf("actual %s mTLS preview/create/retry and pinned server Runner/Vault/literal restore without original source, mTLS status, independent %d-entry content/metadata comparison, one attempt, joined store and history reopen; readiness remains blocked", mode, len(got))
}
