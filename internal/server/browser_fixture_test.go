package server

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
	"ur-backupos/internal/access"
	"ur-backupos/internal/hostmetrics"
	"ur-backupos/internal/restorebinding"
	"ur-backupos/internal/spool"
	"ur-backupos/internal/state"
	"ur-backupos/internal/sysupdate"
	"ur-backupos/internal/testsupport"
)

type browserFixture struct {
	URL          string               `json:"url"`
	CA           string               `json:"ca"`
	Certificates map[string][2]string `json:"certificates"`
	StorageFile  string               `json:"storage_file,omitempty"`
	server       *Server
	ca           certificateFixture
	peers        map[string]certificateFixture
	stop         func()
}

func liveBrowserFixture(t *testing.T, large ...bool) *browserFixture {
	return configuredBrowserFixture(t, false, large...)
}

func configuredBrowserFixture(t *testing.T, restore bool, large ...bool) *browserFixture {
	return browserFixtureWithCapabilities(t, restore, false, large...)
}

func browserFixtureWithCapabilities(t *testing.T, restore, catalogs bool, large ...bool) *browserFixture {
	t.Helper()
	return browserFixtureWithConfig(t, restore, catalogs, nil, large...)
}

func browserFixtureWithConfig(t *testing.T, restore, catalogs bool, setup func(*Config), large ...bool) *browserFixture {
	t.Helper()
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("native state unsupported")
	}
	cfg, ca, admin, _ := fixture(t)
	root := testsupport.TempDir(t)
	ctx := context.Background()
	cfg.StateDir = filepath.Join(root, "state")
	cfg.ManagedIdentities = true
	cfg.Clients = []Client{{ID: "bootstrap-admin", Fingerprint: fingerprint(admin), Role: "administrator"}}
	st, err := state.Initialize(ctx, cfg.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"alpha", "hidden"} {
		for _, err := range []error{st.CreateSource(ctx, state.Source{ID: id, Kind: "qnap"}), st.CreateTarget(ctx, state.Target{ID: id, Kind: "local"}), st.CreatePolicy(ctx, state.Policy{ID: id, SourceID: id, TargetID: id}), st.Enqueue(ctx, state.Job{ID: id, PolicyID: id})} {
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	if len(large) > 0 && large[0] {
		for i := 0; i < 26; i++ {
			if err := st.Enqueue(ctx, state.Job{ID: fmt.Sprintf("alpha-%02d", i), PolicyID: "alpha"}); err != nil {
				t.Fatal(err)
			}
		}
	}
	f := &browserFixture{Certificates: map[string][2]string{}, ca: ca, peers: map[string]certificateFixture{"admin": admin}}
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(ca.certPEM)
	for i, binding := range []struct {
		name string
		role access.Role
	}{{"operator", access.BackupOperator}, {"auditor", access.Auditor}, {"agent", access.Agent}} {
		peer := issue(t, &ca, int64(20+i), x509.ExtKeyUsageClientAuth, false)
		f.peers[binding.name] = peer
		cert, err := access.VerifyClientPEM(peer.certPEM, roots, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		p := access.Principal{ID: binding.name, Role: binding.role, SourceIDs: []string{"alpha"}, RepositoryIDs: []string{"alpha"}}
		token, err := st.InviteIdentity(ctx, p, cert, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if _, err = st.EnrollIdentity(ctx, token, cert, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	var restoreService *localJobService
	if restore {
		now := time.Now().UTC()
		claim, err := st.ClaimNext(ctx, now, 1, time.Minute)
		if err != nil || claim.ID != "alpha" {
			t.Fatal("synthetic restore point", err)
		}
		if err := st.Resolve(ctx, claim, now, state.Outcome{JobID: claim.ID, ExecutionID: claim.ExecutionID, Status: state.Committed, Reference: strings.Repeat("a", 64), Quiescent: true}); err != nil {
			t.Fatal(err)
		}
		parent := filepath.Join(root, "restore-parent")
		if err := os.Mkdir(parent, 0700); err != nil {
			t.Fatal(err)
		}
		profile := filepath.Join(root, "restore-profile")
		if err := restorebinding.Initialize(profile, []restorebinding.Registration{{ID: "restore-volume", PolicyID: "alpha", SourceID: "alpha", RepositoryID: "alpha", Root: parent}}, []string{st.Directory()}); err != nil {
			t.Fatal(err)
		}
		registry, err := restorebinding.Open(profile, []string{st.Directory()})
		if err != nil {
			t.Fatal(err)
		}
		binding, err := registry.Lookup("restore-volume", "alpha")
		if err != nil {
			t.Fatal(err)
		}
		restoreService = &localJobService{restoreAutomatic: true, restoreLiteralV2: true, restoreDestinations: []restorebinding.Binding{binding}}
	}
	st.Close()
	listener, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Listen = listener.Addr().String()
	cfg.BrowserOrigin = "https://" + cfg.Listen
	f.URL = cfg.BrowserOrigin
	if setup != nil {
		setup(&cfg)
	}
	s, err := New(cfg)
	if err != nil {
		listener.Close()
		t.Fatal(err)
	}
	f.server = s
	if restore {
		s.browser.jobs = restoreService
		if catalogs {
			restoreService.catalogEnabled = true
			restoreService.adapter = &browserCatalogProbe{store: s.state}
		}
	}
	run, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- s.Serve(run, listener) }()
	f.stop = sync.OnceFunc(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	t.Cleanup(f.stop)
	// A test may otherwise stop a server that is still starting.
	r, err := f.client(t, "admin").Get("https://" + cfg.Listen + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	write := func(name string, data []byte) string {
		p := filepath.Join(root, name)
		if err := os.WriteFile(p, data, 0600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	f.CA = write("ca.pem", ca.certPEM)
	for name, peer := range f.peers {
		f.Certificates[name] = [2]string{write(name+".pem", peer.certPEM), write(name+".key", peer.keyPEM)}
	}
	return f
}
func (f *browserFixture) client(t *testing.T, name string) *http.Client {
	t.Helper()
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(f.ca.certPEM)
	tr := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, Certificates: []tls.Certificate{f.peers[name].cert}, MinVersion: tls.VersionTLS13}}
	t.Cleanup(tr.CloseIdleConnections)
	return &http.Client{Transport: tr, Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// Explicit isolated development harness. Only synthetic credentials are written
// to temporary private files; output contains no private key or token values.
func TestBrowserLiveFixture(t *testing.T) {
	manifest := os.Getenv("URBACKUPOS_BROWSER_FIXTURE")
	if manifest == "" {
		t.Skip("explicit browser fixture not selected")
	}
	if !filepath.IsAbs(manifest) {
		t.Fatal("absolute manifest path required")
	}
	path := newStorageObservationFixturePath(t)
	now := time.Now().UTC().Truncate(time.Second)
	data := storageFixtureJSON(now, `[{"slot":1,"state":"online","replacement":true},{"slot":2,"state":"missing","replacement":false}]`, fmt.Sprintf(`,"heal":{"checked_at":%q,"result":"incomplete"}`, now.Format(time.RFC3339)))
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	network := t.TempDir()
	if err := os.Chmod(network, 0o700); err != nil {
		t.Fatal(err)
	}
	config := t.TempDir()
	if err := os.Chmod(config, 0o700); err != nil {
		t.Fatal(err)
	}
	keys := t.TempDir()
	if err := os.Chmod(keys, 0o700); err != nil {
		t.Fatal(err)
	}
	updates, enable := updateDirs(t)
	updates.answer(sysupdate.ActionPrepare, sysupdate.Prepared, "", "fixture")
	f := browserFixtureWithConfig(t, false, false, func(c *Config) {
		enable(c)
		c.UpdateSourceDir = syntheticSearch(t)
		c.StorageObservationFile, c.NetworkSpoolDir, c.ConfigDir, c.ConfigSpoolDir, c.ConfigKeyDir = path, network, config, config, keys
		if err := spool.Write(restoredConfigFile(*c), restoredRecord(), 0o600); err != nil {
			t.Fatal(err)
		}
	}, true)
	answerRestoreRequests(t, config)
	offerConfigBackup(t, f, config)
	f.server.browser.notify = testNotifier(t, f.server.browser, nil)
	f.server.browser.notify.sender.Loopback = false
	f.server.browser.services = syntheticServices
	attachSyntheticCertificates(t, f)
	attachSyntheticDisks(t, f.server.browser, syntheticDisks(now))
	f.StorageFile = path
	attachSyntheticHostMetrics(t, f)
	writeLiveBrowserFixture(t, f, manifest)
}

// attachSyntheticHostMetrics gives the live browser fixture a deterministic,
// synthetic node_exporter so the system performance page can be probed.
func attachSyntheticHostMetrics(t *testing.T, f *browserFixture) {
	t.Helper()
	var mu sync.Mutex
	var i, idle, user, rx, tx, read, written int64
	node := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		i++
		idle += 60
		user += 10 + i%5*6
		rx += 3000000 + i%9*2000000
		tx += 400000 + i%4*100000
		read += 38000000
		written += 21000000
		fmt.Fprintf(w, "node_cpu_seconds_total{cpu=\"0\",mode=\"idle\"} %d\nnode_cpu_seconds_total{cpu=\"0\",mode=\"user\"} %d\nnode_memory_MemTotal_bytes 8e9\nnode_memory_MemAvailable_bytes 2e9\nnode_memory_SwapTotal_bytes 4e9\nnode_memory_SwapFree_bytes 3.8e9\nnode_load1 0.84\nnode_load5 0.71\nnode_load15 0.66\nnode_network_receive_bytes_total{device=\"eth0\"} %d\nnode_network_transmit_bytes_total{device=\"eth0\"} %d\nnode_disk_read_bytes_total{device=\"sda\"} %d\nnode_disk_written_bytes_total{device=\"sda\"} %d\nnode_filesystem_size_bytes{mountpoint=\"/\"} 220e9\nnode_filesystem_avail_bytes{mountpoint=\"/\"} 182e9\n", idle, user, rx, tx, read, written)
	}))
	t.Cleanup(node.Close)
	start := time.Now().Add(-40 * hostmetrics.Interval)
	// The clock follows the number of served scrapes, so reading the view never ages the data.
	sampler := hostmetrics.NewSamplerWithClock(node.URL, node.Client(), func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return start.Add(time.Duration(i) * hostmetrics.Interval)
	})
	for i := 0; i < 40; i++ {
		if err := sampler.Poll(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	f.server.browser.hostMetrics.Store(sampler)
}

func TestBrowserRestoreLiveFixture(t *testing.T) {
	manifest := os.Getenv("URBACKUPOS_BROWSER_RESTORE_FIXTURE")
	if manifest == "" {
		t.Skip("explicit restore browser fixture not selected")
	}
	if !filepath.IsAbs(manifest) {
		t.Fatal("absolute manifest path required")
	}
	writeLiveBrowserFixture(t, configuredBrowserFixture(t, true), manifest)
}

// The mode is selected before publishing the fixture, never through a public endpoint.
func TestBrowserCatalogLiveFixture(t *testing.T) {
	manifest := os.Getenv("URBACKUPOS_BROWSER_CATALOG_FIXTURE")
	if manifest == "" {
		t.Skip("explicit catalog browser fixture not selected")
	}
	if !filepath.IsAbs(manifest) {
		t.Fatal("absolute manifest path required")
	}
	f := browserFixtureWithCapabilities(t, true, true)
	mode := os.Getenv("URBACKUPOS_BROWSER_CATALOG_MODE")
	switch mode {
	case "":
	case "queued":
		f.server.browser.jobs.adapter.(*browserCatalogProbe).mode.Store(1)
	case "expired":
		f.server.browser.jobs.adapter.(*browserCatalogProbe).mode.Store(2)
	default:
		t.Fatal("unsupported private fixture mode")
	}
	writeLiveBrowserFixture(t, f, manifest)
}

func writeLiveBrowserFixture(t *testing.T, f *browserFixture, manifest string) {
	t.Helper()
	data, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(manifest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = file.Write(data); err != nil {
		file.Close()
		t.Fatal(err)
	}
	file.Close()
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.NewTimer(30 * time.Minute)
	defer deadline.Stop()
	for {
		select {
		case <-deadline.C:
			t.Fatal("browser fixture timeout")
		case <-ticker.C:
			if _, err := os.Stat(manifest + ".stop"); err == nil {
				return
			}
		}
	}
}
