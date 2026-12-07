package server

import (
	"os"
	"path/filepath"
	"testing"

	"ur-backupos/internal/pki"
	"ur-backupos/internal/secrets"
	"ur-backupos/internal/testsupport"
)

// twoTierIssuer builds an offline root and an appliance intermediate and
// returns the root PEM and the issuer configuration.
func twoTierIssuer(t *testing.T) ([]byte, *ClientIssuer) {
	t.Helper()
	base := testsupport.TempDir(t)
	offline, appliance := filepath.Join(base, "offline"), filepath.Join(base, "appliance")
	for _, dir := range []string{offline, appliance} {
		if err := secrets.InitializeIdentity(dir); err != nil {
			t.Fatal(err)
		}
	}
	root, request, issued := filepath.Join(base, "root"), filepath.Join(base, "request"), filepath.Join(base, "issued")
	if err := pki.InitializeRoot(root, filepath.Join(offline, "recipient.txt")); err != nil {
		t.Fatal(err)
	}
	if err := pki.CreateIntermediateRequest(request, filepath.Join(appliance, "recipient.txt")); err != nil {
		t.Fatal(err)
	}
	if err := pki.IssueIntermediate(root, filepath.Join(offline, "identity.txt"), filepath.Join(request, "request.pem"), issued); err != nil {
		t.Fatal(err)
	}
	rootPEM, err := os.ReadFile(filepath.Join(root, "ca.pem"))
	if err != nil {
		t.Fatal(err)
	}
	return rootPEM, &ClientIssuer{RequestDir: request, IdentityFile: filepath.Join(appliance, "identity.txt"), CertificateFile: filepath.Join(issued, "intermediate.pem")}
}

func TestClientIssuerMustChainToConfiguredRoots(t *testing.T) {
	rootPEM, issuer := twoTierIssuer(t)
	f := browserFixtureWithConfig(t, false, false, func(c *Config) {
		existing, err := os.ReadFile(c.ClientCAFile)
		if err != nil {
			t.Fatal(err)
		}
		combined := filepath.Join(filepath.Dir(issuer.RequestDir), "client-ca.pem")
		if err := os.WriteFile(combined, append(existing, rootPEM...), 0600); err != nil {
			t.Fatal(err)
		}
		c.ClientCAFile = combined
		c.ClientIssuer = issuer
	})
	if f.server.issuer == nil {
		t.Fatal("client issuer not loaded")
	}
	// Without its root in the client CA file the intermediate is refused.
	cfg, _, _, _ := fixture(t)
	cfg.ManagedIdentities = true
	cfg.StateDir = filepath.Join(testsupport.TempDir(t), "state")
	cfg.ClientIssuer = issuer
	if s, err := New(cfg); err == nil {
		s.Close()
		t.Fatal("intermediate accepted without its root")
	}
	bad := *issuer
	bad.CertificateFile = "relative.pem"
	cfg.ClientIssuer = &bad
	if s, err := New(cfg); err == nil {
		s.Close()
		t.Fatal("relative issuer path accepted")
	}
}
