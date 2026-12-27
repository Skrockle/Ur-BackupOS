package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ur-backupos/internal/acmecert"
	"ur-backupos/internal/testsupport"
)

func TestWebACMEOriginAndConfiguration(t *testing.T) {
	base := testsupport.TempDir(t)
	store := filepath.Join(base, "acme")
	if err := os.Mkdir(store, 0o700); err != nil {
		t.Fatal(err)
	}
	token := filepath.Join(base, "token")
	if err := os.WriteFile(token, []byte("synthetic-token"), 0o600); err != nil {
		t.Fatal(err)
	}
	acme := &acmecert.Config{DirectoryURL: "https://127.0.0.1:9/dir", Domain: "backup.ubos.test", StateDir: store, DNS: acmecert.DNSConfig{Provider: "cloudflare", ZoneID: strings.Repeat("a", 32), TokenFile: token}}
	web := freeLoopback(t)
	port := web[strings.LastIndex(web, ":")+1:]
	f := browserFixtureWithConfig(t, false, false, func(c *Config) {
		c.WebListen = web
		c.BrowserOrigin = "https://backup.ubos.test:" + port
		c.ConsoleAccounts = true
		c.WebACME = acme
	})
	if f.server.acme == nil || f.server.acme.Current() != nil {
		t.Fatal("ACME manager not configured")
	}
	// The cleanup may otherwise stop a server that is still starting.
	r, err := f.client(t, "admin").Get(f.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	cfg, _, _, _ := fixture(t)
	cfg.ManagedIdentities = true
	cfg.StateDir = filepath.Join(testsupport.TempDir(t), "state")
	for _, change := range []func(*Config){
		func(c *Config) {
			c.WebListen = web
			c.BrowserOrigin = "https://" + web
			c.ConsoleAccounts = true
			c.WebACME = acme
		}, // origin must name the domain
		func(c *Config) {
			c.BrowserOrigin = "https://backup.ubos.test:" + port
			c.ConsoleAccounts = true
			c.WebACME = acme
		}, // needs the web listener
	} {
		bad := cfg
		change(&bad)
		if s, err := New(bad); err == nil {
			s.Close()
			t.Fatal("invalid web ACME configuration accepted")
		}
	}
}
