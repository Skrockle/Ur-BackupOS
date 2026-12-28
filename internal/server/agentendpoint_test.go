package server

import (
	"bytes"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"ur-backupos/internal/pki"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/testsupport"
)

func TestAgentEndpointNamesTheAgentListenerAndItsTrust(t *testing.T) {
	if !privatefs.Supported() {
		t.Skip("private files unsupported")
	}
	now := time.Now().UTC()
	base := testsupport.TempDir(t)
	write := func(name string, data []byte) string {
		path := filepath.Join(base, name)
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	for _, name := range []string{"ca", "other"} {
		if err := pki.InitializeServerCA(filepath.Join(base, name), now); err != nil {
			t.Fatal(err)
		}
	}
	cert, key, err := pki.IssueServer(filepath.Join(base, "ca"), netip.MustParseAddr("192.168.1.20"), nil, now)
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{Listen: "192.168.1.20:9300", WebListen: "192.168.1.20:9301", CertificateFile: write("server.pem", cert), KeyFile: write("server.key", key), ServerCAFile: filepath.Join(base, "ca", "ca.pem")}
	ca, err := os.ReadFile(cfg.ServerCAFile)
	if err != nil {
		t.Fatal(err)
	}
	endpoint, err := cfg.AgentEndpoint(now)
	if err != nil || !bytes.Equal(endpoint.ServerCAPEM, ca) || len(endpoint.URLs) != 1 || endpoint.URLs[0] != "https://192.168.1.20:9300" {
		t.Fatalf("%v %v", endpoint.URLs, err)
	}
	// Without a server CA the certificate itself is the anchor, as before.
	legacy := cfg
	legacy.ServerCAFile = ""
	if endpoint, err = legacy.AgentEndpoint(now); err != nil || !bytes.Equal(endpoint.ServerCAPEM, cert) {
		t.Fatal("old appliance has no agent endpoint", err)
	}
	for name, change := range map[string]func(*Config){
		"foreign CA":      func(c *Config) { c.ServerCAFile = filepath.Join(base, "other", "ca.pem") },
		"missing CA":      func(c *Config) { c.ServerCAFile = filepath.Join(base, "none.pem") },
		"foreign address": func(c *Config) { c.Listen = "192.168.1.21:9300" },
		"no fixed port":   func(c *Config) { c.Listen = "192.168.1.20:0" },
	} {
		bad := cfg
		change(&bad)
		if _, err := bad.AgentEndpoint(now); err == nil {
			t.Fatal("accepted", name)
		}
	}
	if _, err := cfg.AgentEndpoint(now.Add(3 * 365 * 24 * time.Hour)); err == nil {
		t.Fatal("expired certificate offered to agents")
	}
}
