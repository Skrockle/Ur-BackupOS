package acmecert

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func validConfig(dir string) Config {
	return Config{DirectoryURL: "https://acme.example/dir", Domain: "backup.example.org", StateDir: dir, DNS: DNSConfig{Provider: "cloudflare", ZoneID: strings.Repeat("a", 32), TokenFile: filepath.Join(dir, "token")}}
}

func TestConfigurationIsStrict(t *testing.T) {
	dir := t.TempDir()
	if err := validConfig(dir).Validate(); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*Config){
		func(c *Config) { c.DirectoryURL = "http://acme.example/dir" },
		func(c *Config) { c.Domain = "*.example.org" },
		func(c *Config) { c.Domain = "Backup.example.org" },
		func(c *Config) { c.Domain = "localhost" },
		func(c *Config) { c.StateDir = "relative" },
		func(c *Config) { c.DNS.Provider = "route53" },
		func(c *Config) { c.DNS.ZoneID = "zone/../x" },
		func(c *Config) { c.DNS.TokenFile = "token" },
		func(c *Config) { c.PropagationSeconds = 9999 },
		func(c *Config) { c.Contact = "a@b.c\nX: y" },
	} {
		c := validConfig(dir)
		change(&c)
		if c.Validate() == nil {
			t.Fatal("invalid ACME configuration accepted", c)
		}
	}
	open := t.TempDir()
	if err := os.Chmod(open, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := New(validConfig(open), &recorder{}); err == nil {
		t.Fatal("non-private state directory accepted")
	}
}

type recorder struct{ present, cleaned []string }

func (r *recorder) Present(_ context.Context, fqdn, value string) error {
	r.present = append(r.present, fqdn)
	return nil
}
func (r *recorder) CleanUp(_ context.Context, fqdn, value string) error {
	r.cleaned = append(r.cleaned, fqdn)
	return nil
}

func TestCloudflareProviderCreatesAndDeletesRecord(t *testing.T) {
	const token = "synthetic-zone-token"
	var created, deleted bool
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(403)
			return
		}
		switch {
		case r.Method == "POST" && r.URL.Path == "/zones/"+strings.Repeat("a", 32)+"/dns_records":
			var body map[string]any
			data, _ := io.ReadAll(r.Body)
			if json.Unmarshal(data, &body) != nil || body["type"] != "TXT" || body["name"] != "_acme-challenge.backup.example.org" || body["content"] != "value" {
				w.WriteHeader(400)
				return
			}
			created = true
			w.Write([]byte(`{"success":true,"result":{"id":"0123abcd"}}`))
		case r.Method == "DELETE" && r.URL.Path == "/zones/"+strings.Repeat("a", 32)+"/dns_records/0123abcd":
			deleted = true
			w.Write([]byte(`{"success":true,"result":{"id":"0123abcd"}}`))
		default:
			w.WriteHeader(404)
			w.Write([]byte(`{"success":false}`))
		}
	}))
	defer api.Close()
	dir := t.TempDir()
	tokenFile := filepath.Join(dir, "token")
	if err := os.WriteFile(tokenFile, []byte(token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cf, err := NewCloudflare(DNSConfig{Provider: "cloudflare", ZoneID: strings.Repeat("a", 32), TokenFile: tokenFile})
	if err != nil {
		t.Fatal(err)
	}
	cf.base = api.URL
	ctx := context.Background()
	if err := cf.Present(ctx, "_acme-challenge.backup.example.org.", "value"); err != nil || !created {
		t.Fatal("record not created", err)
	}
	if err := cf.CleanUp(ctx, "_acme-challenge.backup.example.org.", "value"); err != nil || !deleted {
		t.Fatal("record not deleted", err)
	}
	cf.token = "wrong"
	if err := cf.Present(ctx, "_acme-challenge.backup.example.org.", "value"); err == nil || strings.Contains(err.Error(), "wrong") || strings.Contains(err.Error(), token) {
		t.Fatal("rejected request or token in error", err)
	}
	if err := os.Chmod(tokenFile, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := NewCloudflare(DNSConfig{Provider: "cloudflare", ZoneID: strings.Repeat("a", 32), TokenFile: tokenFile}); err == nil {
		t.Fatal("world-readable token file accepted")
	}
}

// challtestsrv publishes TXT records in Pebble's mock DNS server.
type challtestsrv struct{ management string }

func (c challtestsrv) post(path string, body map[string]string) error {
	data, _ := json.Marshal(body)
	res, err := http.Post(c.management+path, "application/json", bytes.NewReader(data))
	if err != nil {
		return err
	}
	res.Body.Close()
	if res.StatusCode != 200 {
		return fmt.Errorf("challtestsrv %s: %d", path, res.StatusCode)
	}
	return nil
}
func (c challtestsrv) Present(_ context.Context, fqdn, value string) error {
	return c.post("/set-txt", map[string]string{"host": fqdn, "value": value})
}
func (c challtestsrv) CleanUp(_ context.Context, fqdn, value string) error {
	return c.post("/clear-txt", map[string]string{"host": fqdn})
}

func waitPort(t *testing.T, addr string) {
	t.Helper()
	for i := 0; i < 100; i++ {
		if c, err := net.Dial("tcp", addr); err == nil {
			c.Close()
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("not listening:", addr)
}

// TestPebbleIssuesAndRenews runs a real ACME DNS-01 order against a local
// Pebble. Opt-in: URBACKUPOS_PEBBLE_BIN names a directory with pebble and
// pebble-challtestsrv, URBACKUPOS_PEBBLE_SRC the Pebble source tree (for its
// test configuration and TLS certificate).
func TestPebbleIssuesAndRenews(t *testing.T) {
	bin, src := os.Getenv("URBACKUPOS_PEBBLE_BIN"), os.Getenv("URBACKUPOS_PEBBLE_SRC")
	if bin == "" || src == "" {
		t.Skip("Pebble not selected")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	dns := exec.CommandContext(ctx, filepath.Join(bin, "pebble-challtestsrv"), "-dnsserver", "127.0.0.1:18053", "-management", "127.0.0.1:18055", "-http01", "", "-https01", "", "-tlsalpn01", "", "-doh", "")
	pebble := exec.CommandContext(ctx, filepath.Join(bin, "pebble"), "-config", "test/config/pebble-config.json", "-dnsserver", "127.0.0.1:18053")
	pebble.Dir = src
	pebble.Env = append(os.Environ(), "PEBBLE_VA_NOSLEEP=1", "PEBBLE_WFE_NONCEREJECT=0")
	for _, cmd := range []*exec.Cmd{dns, pebble} {
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	}
	waitPort(t, "127.0.0.1:18055")
	waitPort(t, "127.0.0.1:14000")
	waitPort(t, "127.0.0.1:15000")
	state := t.TempDir()
	// Pebble's directory TLS uses its minica; issued chains end at a
	// per-run root served on the management port.
	minica, err := os.ReadFile(filepath.Join(src, "test/certs/pebble.minica.pem"))
	if err != nil {
		t.Fatal(err)
	}
	insecure := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}} // test-only fetch of Pebble's per-run root
	res, err := insecure.Get("https://127.0.0.1:15000/roots/0")
	if err != nil {
		t.Fatal(err)
	}
	issuerRoot, _ := io.ReadAll(res.Body)
	res.Body.Close()
	caFile := filepath.Join(state, "ca.pem")
	if err := os.WriteFile(caFile, append(append(minica, '\n'), issuerRoot...), 0o600); err != nil {
		t.Fatal(err)
	}
	store := filepath.Join(state, "acme")
	if err := os.Mkdir(store, 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := Config{DirectoryURL: "https://localhost:14000/dir", Domain: "backup.ubos.test", StateDir: store, DirectoryCAFile: caFile, PropagationSeconds: 1, DNS: DNSConfig{Provider: "cloudflare", ZoneID: "0", TokenFile: caFile}}
	m, err := New(cfg, challtestsrv{management: "http://127.0.0.1:18055"})
	if err != nil {
		t.Fatal(err)
	}
	if !m.Due(time.Now()) {
		t.Fatal("empty state not due")
	}
	if err := m.Obtain(ctx); err != nil {
		t.Fatal(err)
	}
	first := m.Current()
	if first == nil || first.Leaf.DNSNames[0] != "backup.ubos.test" || m.Due(time.Now()) {
		t.Fatal("certificate not installed")
	}
	// A restart loads the stored pair without the network.
	again, err := New(cfg, challtestsrv{management: "http://127.0.0.1:18055"})
	if err != nil || again.Current() == nil || !bytes.Equal(again.Current().Leaf.Raw, first.Leaf.Raw) {
		t.Fatal("stored certificate not reloaded", err)
	}
	// Renewal with the same account replaces the pair.
	if err := m.Obtain(ctx); err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(m.Current().Leaf.Raw, first.Leaf.Raw) {
		t.Fatal("renewal kept the old certificate")
	}
	// A new account must prove control again (valid authorizations are
	// reused per account); without a published record nothing is issued.
	other := filepath.Join(state, "acme-other")
	if err := os.Mkdir(other, 0o700); err != nil {
		t.Fatal(err)
	}
	cfgOther := cfg
	cfgOther.StateDir = other
	failed, err := New(cfgOther, failing{})
	if err != nil {
		t.Fatal(err)
	}
	if err := failed.Obtain(ctx); err == nil || failed.Current() != nil {
		t.Fatal("order without DNS record succeeded")
	}
	if _, err := os.Stat(filepath.Join(other, "certificate.pem")); !os.IsNotExist(err) {
		t.Fatal("failed order wrote a certificate")
	}
}

type failing struct{}

func (failing) Present(context.Context, string, string) error { return fmt.Errorf("provider down") }
func (failing) CleanUp(context.Context, string, string) error { return nil }
