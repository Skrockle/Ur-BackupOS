package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/secrets"
)

// connectFixture is the console with a pool whose storage is synthetic and
// with a computer that sends the returned request.
func connectFixture(t *testing.T) (*browserFixture, catalogBrowserSession, string, *computerFixture) {
	t.Helper()
	f, admin, root := computerConsole(t)
	donor := newComputerFixture(t)
	writeAgentPrograms(t, filepath.Join(root, "programs"))
	b := f.server.browser
	cfg := b.computers.cfg
	if err := errors.Join(os.WriteFile(filepath.Join(root, "ca.pem"), f.ca.certPEM, 0o600), secrets.InitializeIdentity(filepath.Join(root, "recovery"))); err != nil {
		t.Fatal(err)
	}
	cfg.AgentPlans.Setup.RecoveryRecipient = filepath.Join(root, "recovery/recipient.txt")
	fake := &computerFixture{planFixture: &planFixture{store: f.server.state, cfg: cfg, recipient: donor.recipient, fail: map[string]bool{}, fenced: map[string]bool{}}, issuer: donor.issuer, roots: donor.roots}
	b.computers.close()
	b.computers = fake.owner()
	t.Cleanup(b.computers.close)
	b.pairs.computers = b.computers
	pool := fmt.Sprintf(`{"version":1,"observed_at":%q,"capacity":{"total_bytes":20000000000000,"free_bytes":10900000000000},"devices":[{"slot":1,"state":"online","replacement":false}]}`, time.Now().UTC().Format(time.RFC3339))
	b.storageObservationFile = newStorageObservationFixturePath(t)
	if err := os.WriteFile(b.storageObservationFile, []byte(pool), 0o600); err != nil {
		t.Fatal(err)
	}
	return f, admin, donor.setup.Request, fake
}

// TestBrowserConnectLiveFixture is for tools/browser-connect-check.cjs.
func TestBrowserConnectLiveFixture(t *testing.T) {
	manifest := os.Getenv("URBACKUPOS_BROWSER_CONNECT_FIXTURE")
	if manifest == "" {
		t.Skip("explicit browser fixture not selected")
	}
	if !filepath.IsAbs(manifest) {
		t.Fatal("absolute manifest path required")
	}
	f, _, request, fake := connectFixture(t)
	ca := filepath.Join(t.TempDir(), "ca.pem")
	data, err := json.Marshal(map[string]any{"url": f.URL, "ca": ca, "certificates": f.Certificates, "request": request})
	if err = errors.Join(err, os.WriteFile(ca, f.ca.certPEM, 0o600), os.WriteFile(manifest+".new", data, 0o600), os.Rename(manifest+".new", manifest)); err != nil {
		t.Fatal(err)
	}
	pairs := f.server.browser.pairs
	for end := time.Now().Add(4 * time.Minute); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		if _, err = os.Stat(manifest + ".expire"); err == nil {
			pairs.mu.Lock()
			for name, r := range pairs.records {
				r.Created = r.Created.Add(-time.Hour)
				pairs.records[name] = r
			}
			pairs.mu.Unlock()
			_ = os.Remove(manifest + ".expire")
		}
		if _, err = os.Stat(manifest + ".enroll"); err == nil {
			pairs.mu.Lock()
			file := pairs.files["laptop"]
			pairs.mu.Unlock()
			cert, err := access.VerifyAgentPEM([]byte(file.setup.Certificate), fake.roots, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			if _, err = f.server.state.EnrollIdentity(context.Background(), file.setup.Token, cert, time.Now()); err != nil {
				t.Fatal(err)
			}
			_ = os.Remove(manifest + ".enroll")
		}
		if _, err = os.Stat(manifest + ".stop"); err == nil {
			return
		}
	}
	t.Error("the browser did not end")
}
