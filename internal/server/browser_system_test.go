package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"ur-backupos/internal/hostmetrics"
	"ur-backupos/internal/testsupport"
)

func TestBrowserSystemPageIsAdminOnlyReadOnlyAndHonest(t *testing.T) {
	f := liveBrowserFixture(t)
	admin := catalogBrowserLogin(t, f, "admin")
	call := func(s catalogBrowserSession, method, path string, form url.Values, want int) string {
		t.Helper()
		status, body := catalogBrowserCall(t, f, s, method, path, form)
		if status != want {
			t.Fatalf("%s %s returned %d, want %d", method, path, status, want)
		}
		return body
	}
	body := call(admin, http.MethodGet, "/admin/system", nil, 200)
	if !strings.Contains(body, "No local system measurement configured") || !strings.Contains(body, `href="/admin/system"`) {
		t.Fatal("unconfigured state not shown")
	}
	var n atomic.Int64
	node := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		i := n.Add(1)
		fmt.Fprintf(w, "node_cpu_seconds_total{cpu=\"0\",mode=\"idle\"} %d\nnode_cpu_seconds_total{cpu=\"0\",mode=\"user\"} %d\nnode_memory_MemTotal_bytes 8e9\nnode_memory_MemAvailable_bytes 2e9\nnode_load1 0.5\nnode_load5 0.4\nnode_load15 0.3\nnode_network_receive_bytes_total{device=\"eth0\"} %d\n", 100+i*10, i*10, i*3000000)
	}))
	defer node.Close()
	sampler := hostmetrics.NewSampler(node.URL, node.Client())
	for i := 0; i < 3; i++ {
		if err := sampler.Poll(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	f.server.browser.hostMetrics.Store(sampler)
	body = call(admin, http.MethodGet, "/admin/system", nil, 200)
	for _, text := range []string{"System performance", "CPU load", "50.0 %", "75 %", "Unavailable", `class="chart"`, "Temperatures and SMART"} {
		if !strings.Contains(body, text) {
			t.Errorf("missing %q", text)
		}
	}
	if strings.Contains(body, "<form") && strings.Contains(body, `action="/admin/system`) {
		t.Fatal("system action exposed")
	}
	for _, role := range []string{"operator", "auditor"} {
		other := catalogBrowserLogin(t, f, role)
		b := call(other, http.MethodGet, "/admin/system", nil, 403)
		if strings.Contains(b, `href="/admin/system"`) || strings.Contains(b, "CPU load") {
			t.Fatal("system exposed to", role)
		}
	}
	call(admin, http.MethodGet, "/admin/system?x=1", nil, 400)
	call(admin, http.MethodPost, "/admin/system", url.Values{"csrf": {admin.csrf}}, 405)
}

func TestHostMetricsSourceRequiresPinnedTLSAndExplicitIP(t *testing.T) {
	dir := testsupport.TempDir(t)
	write := func(name string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	ok := HostMetricsSource{URL: "https://127.0.0.1:9100/metrics", CAFile: write("ca"), ClientCertFile: write("c"), ClientKeyFile: write("k")}
	for name, mutate := range map[string]func(*HostMetricsSource){
		"plain http":    func(c *HostMetricsSource) { c.URL = "http://127.0.0.1:9100/metrics" },
		"hostname":      func(c *HostMetricsSource) { c.URL = "https://localhost:9100/metrics" },
		"no port":       func(c *HostMetricsSource) { c.URL = "https://127.0.0.1/metrics" },
		"query":         func(c *HostMetricsSource) { c.URL = "https://127.0.0.1:9100/metrics?x=1" },
		"other path":    func(c *HostMetricsSource) { c.URL = "https://127.0.0.1:9100/admin" },
		"userinfo":      func(c *HostMetricsSource) { c.URL = "https://u:p@127.0.0.1:9100/metrics" },
		"relative path": func(c *HostMetricsSource) { c.CAFile = "ca.pem" },
	} {
		c := ok
		mutate(&c)
		if _, err := newHostMetricsSampler(&c); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	// A syntactically valid source with unusable key material must still fail.
	if _, err := newHostMetricsSampler(&ok); err == nil {
		t.Error("invalid key material accepted")
	}
}
