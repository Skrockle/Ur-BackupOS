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
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/access"
	native "ur-backupos/internal/restic"
	"ur-backupos/internal/server"
	"ur-backupos/internal/state"
)

func TestNativeServerCatalogMTLSCreateBrowseScopeAndRevocation(t *testing.T) {
	f := sourceAdapterFixtureCatalogOptions(t, false, true, false, false, true)
	ctx := context.Background()
	expected, err := manifest(f.config.Bindings[0].SourcePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.store.Enqueue(ctx, state.Job{ID: "server-catalog-point", PolicyID: "lab-daily"}); err != nil {
		t.Fatal(err)
	}
	stop := runQualifiedNativeRunner(t, f.store, f.adapter)
	awaitNativeJob(t, f.store, "server-catalog-point", "succeeded")
	stop()
	if err := f.adapter.Close(); err != nil {
		t.Fatal(err)
	}
	cfg, roots, admin, ca := managedJobServerConfigWithCA(t, f)
	cfg.LocalJobs.Restores = &server.LocalRestores{Catalogs: true, Destinations: []server.LocalRestoreDestination{{Registry: filepath.Join(f.lab.root, "restore-bindings"), DestinationID: f.config.RestoreDestinations[0].ID(), PolicyID: "lab-daily"}}}
	type peer struct {
		id          string
		certificate networkCertificate
	}
	var peers []peer
	for i, role := range []access.Role{access.BackupOperator, access.Auditor, access.BackupOperator} {
		certificate := issueNetworkCertificate(t, &ca, int64(9850+i), false)
		credential, err := access.VerifyClientCertificate(certificate.parsed, roots, nil, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		id := []string{"catalog-operator", "catalog-auditor", "catalog-foreign"}[i]
		principal := access.Principal{ID: id, Role: role, SourceIDs: []string{"lab-source"}, RepositoryIDs: []string{"lab-repo"}}
		if i == 2 {
			if err := f.store.CreateSource(ctx, state.Source{ID: "foreign", Kind: "linux"}); err != nil {
				t.Fatal(err)
			}
			principal.SourceIDs = []string{"foreign"}
		}
		token, err := f.store.InviteIdentity(ctx, principal, credential, time.Now().UTC())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.store.EnrollIdentity(ctx, token, credential, time.Now().UTC()); err != nil {
			t.Fatal(err)
		}
		peers = append(peers, peer{id, certificate})
	}
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(f.config.Bindings[0].SourcePath, filepath.Join(f.lab.root, "server-catalog-original-unavailable")); err != nil {
		t.Fatal(err)
	}
	frontend, err := server.New(cfg)
	if err != nil {
		t.Fatal("catalog server profile", err)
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
				t.Error("catalog server shutdown", err)
			}
		case <-time.After(12 * time.Second):
			frontend.Close()
			t.Error("catalog server did not join")
		}
	}
	defer shutdown()
	client := func(certificate networkCertificate) *http.Client {
		transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, Certificates: []tls.Certificate{certificate.certificate}, MinVersion: tls.VersionTLS13}}
		t.Cleanup(transport.CloseIdleConnections)
		return &http.Client{Transport: transport, Timeout: 15 * time.Second}
	}
	operator, auditor, administrator := client(peers[0].certificate), client(peers[1].certificate), client(admin)
	origin := "https://" + listener.Addr().String()
	post := func(client *http.Client, path, body string, want int) []byte {
		t.Helper()
		request, err := http.NewRequest("POST", origin+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Content-Type", "application/json")
		response, err := client.Do(request)
		if err != nil {
			t.Fatal("catalog mTLS", err)
		}
		raw, readErr := io.ReadAll(io.LimitReader(response.Body, (1<<20)+8192))
		response.Body.Close()
		if readErr != nil || response.StatusCode != want {
			t.Fatalf("catalog endpoint %s status %d want %d", path, response.StatusCode, want)
		}
		if response.Header.Get("Cache-Control") != "no-store" {
			t.Fatal("cacheable catalog response")
		}
		for _, hidden := range []string{`"snapshot_id":`, `"snapshot_digest":`, `"runtime_digest":`, `"reference":`, `"root":`, `"uid":`, `"gid":`, `"linktarget":`, `"content":`} {
			if strings.Contains(string(raw), hidden) {
				t.Fatal("private catalog metadata emitted", hidden)
			}
		}
		return raw
	}
	body := `{"id":"server-catalog","point_job_id":"server-catalog-point","destination_id":"restore-volume"}`
	post(auditor, "/api/v1/catalogs", body, 404)
	foreign := client(peers[2].certificate)
	post(foreign, "/api/v1/catalogs", body, 404)
	for range 2 {
		post(operator, "/api/v1/catalogs", body, 202)
	}
	post(operator, "/api/v1/catalogs", `{"id":"server-catalog","point_job_id":"foreign","destination_id":"restore-volume"}`, 404)
	var view native.CatalogView
	until := time.Now().Add(time.Minute)
	for time.Now().Before(until) {
		raw := post(operator, "/api/v1/catalogs/status", `{"id":"server-catalog"}`, 200)
		if err := json.Unmarshal(raw, &view); err != nil {
			t.Fatal(err)
		}
		if view.Status == "available" {
			break
		}
		if view.Status != "queued" && view.Status != "running" && view.Status != "reconciling" {
			t.Fatal("unexpected catalog lifecycle", view.Status)
		}
		if view.Directory != nil {
			t.Fatal("pending status included content")
		}
		time.Sleep(25 * time.Millisecond)
	}
	if view.Status != "available" || view.PointTime == nil || view.Completed == nil || view.Expires == nil || view.Directory != nil {
		t.Fatal("available catalog status missing verified times", view.Status)
	}
	seen := map[string]native.RestoreDirectoryEntry{}
	directories := []string{"."}
	for i := 0; i < len(directories); i++ {
		offset := 0
		for {
			request, _ := json.Marshal(struct {
				ID        string `json:"id"`
				Directory string `json:"directory"`
				Offset    int    `json:"offset"`
			}{"server-catalog", directories[i], offset})
			raw := post(operator, "/api/v1/catalogs/directory", string(request), 200)
			var page native.CatalogView
			if json.Unmarshal(raw, &page) != nil || page.Status != "available" || page.Directory == nil || page.Directory.Directory != directories[i] || len(page.Directory.Entries) > 25 {
				t.Fatal("verified catalog directory response")
			}
			for _, entry := range page.Directory.Entries {
				if _, duplicate := seen[entry.Path]; duplicate {
					t.Fatal("duplicate native HTTP entry")
				}
				seen[entry.Path] = entry
				if entry.Type == "dir" {
					directories = append(directories, entry.Path)
				}
			}
			if page.Directory.NextOffset == -1 {
				break
			}
			if page.Directory.NextOffset <= offset {
				t.Fatal("non-advancing directory page")
			}
			offset = page.Directory.NextOffset
		}
	}
	if len(seen) != len(expected) {
		t.Fatal("HTTP catalog differs from independent source manifest count", len(seen), len(expected))
	}
	for name, want := range expected {
		entry, ok := seen[name]
		if !ok {
			t.Fatal("HTTP catalog lost member", name)
		}
		mode := os.FileMode(want.Mode)
		kind := "file"
		if mode.IsDir() {
			kind = "dir"
		} else if mode&os.ModeSymlink != 0 {
			kind = "symlink"
		}
		if entry.Type != kind || kind == "file" && (entry.Size != uint64(want.Size) || entry.Modified.UnixNano() != want.Modified) {
			t.Fatal("HTTP catalog metadata mismatch", name)
		}
	}
	post(operator, "/api/v1/catalogs/directory", `{"id":"server-catalog","directory":"../outside","offset":0}`, 400)
	post(operator, "/api/v1/catalogs/directory", `{"id":"server-catalog","directory":".","offset":-1}`, 400)
	post(auditor, "/api/v1/catalogs/status", `{"id":"server-catalog"}`, 404)
	post(foreign, "/api/v1/catalogs/status", `{"id":"server-catalog"}`, 404)
	post(administrator, "/api/v1/identities/revoke", `{"id":"catalog-operator"}`, 200)
	post(operator, "/api/v1/catalogs/status", `{"id":"server-catalog"}`, 401)
	post(administrator, "/api/v1/catalogs/status", `{"id":"server-catalog"}`, 200)
	parent, err := f.config.RestoreDestinations[0].OpenParent()
	if err != nil {
		t.Fatal(err)
	}
	dir, err := parent.Open(".")
	if err != nil {
		parent.Close()
		t.Fatal(err)
	}
	names, err := dir.Readdirnames(-1)
	dir.Close()
	parent.Close()
	if err != nil || len(names) != 0 {
		t.Fatal("catalog HTTP created restore target")
	}
	post(administrator, "/api/v1/catalogs/status", `{"id":"server-catalog","now":9999999999}`, 400)
	shutdown()
	reopened, err := state.Open(ctx, cfg.StateDir)
	if err != nil {
		t.Fatal("catalog server store join", err)
	}
	defer reopened.Close()
	inv, err := reopened.Inventory(ctx)
	if err != nil || len(inv) != 2 {
		t.Fatal("catalog HTTP duplicated jobs", err)
	}
	for _, c := range inv {
		if c.ID == "server-catalog" && (c.State != "succeeded" || c.Attempt != 1 || c.Kind != state.CatalogJob) {
			t.Fatal("catalog did not commit exactly once")
		}
	}
	// Retire through the real private owner using a test clock, then expose
	// only the persistent expired observation through a restarted HTTP server.
	nativeConfig := f.config
	nativeConfig.Store = reopened
	maintenance, err := native.Open(ctx, nativeConfig)
	if err != nil {
		t.Fatal(err)
	}
	if err := maintenance.Recover(ctx, inv); err != nil {
		t.Fatal(err)
	}
	var catalogExecution string
	for _, c := range inv {
		if c.ID == "server-catalog" {
			catalogExecution = c.ExecutionID
		}
	}
	journal := filepath.Join(f.config.RuntimeDirectory, "catalogs", catalogExecution)
	if err := maintenance.SweepExpiredCatalogs(ctx, nativeCatalogExpiry(t, journal)); err != nil {
		t.Fatal(err)
	}
	if err := maintenance.Close(); err != nil {
		t.Fatal(err)
	}
	if err := reopened.Close(); err != nil {
		t.Fatal(err)
	}
	second, err := server.New(cfg)
	if err != nil {
		t.Fatal("retired catalog server restart", err)
	}
	secondListener, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		second.Close()
		t.Fatal(err)
	}
	secondCtx, cancelSecond := context.WithCancel(ctx)
	secondDone := make(chan error, 1)
	go func() { secondDone <- second.Serve(secondCtx, secondListener) }()
	defer func() {
		cancelSecond()
		select {
		case err := <-secondDone:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(12 * time.Second):
			second.Close()
			t.Error("retired catalog server did not join")
		}
	}()
	origin = "https://" + secondListener.Addr().String()
	var expired native.CatalogView
	raw := post(administrator, "/api/v1/catalogs/directory", `{"id":"server-catalog","directory":".","offset":0}`, 200)
	if json.Unmarshal(raw, &expired) != nil || expired.Status != "expired" || expired.Directory != nil || expired.PointTime == nil {
		t.Fatal("retired HTTP response exposed data or lost point time")
	}
	post(operator, "/api/v1/catalogs/status", `{"id":"server-catalog"}`, 401)
	t.Logf("actual managed server/mTLS/operator CatalogJobs create/retry/status and %d independent metadata entries through POST directory pages without original; auditor/revocation boundaries, no target, one attempt and joined State passed", len(seen))
}
