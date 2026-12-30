package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestBrowserLoginLiveFixture is a console with an account that has a second
// factor, for tools/browser-login-check.cjs.
func TestBrowserLoginLiveFixture(t *testing.T) {
	manifest := os.Getenv("URBACKUPOS_BROWSER_LOGIN_FIXTURE")
	if manifest == "" {
		t.Skip("explicit browser fixture not selected")
	}
	if !filepath.IsAbs(manifest) {
		t.Fatal("absolute manifest path required")
	}
	f, origin, secret := accountFixture(t)
	limit, err := newSessionLimit(filepath.Join(t.TempDir(), "session"))
	if err != nil {
		t.Fatal(err)
	}
	f.server.browser.limit = limit
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err = os.WriteFile(ca, f.ca.certPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	write := func() {
		data, err := json.Marshal(map[string]any{"url": origin, "ca": ca, "certificates": f.Certificates, "code": totpCode(t, secret, time.Now().Add(-30*time.Second)), "later": totpCode(t, secret, time.Now().Add(30*time.Second))})
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(manifest+".new", data, 0o600); err != nil {
			t.Fatal(err)
		}
		if err = os.Rename(manifest+".new", manifest); err != nil {
			t.Fatal(err)
		}
	}
	write()
	last := time.Now()
	for end := time.Now().Add(4 * time.Minute); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		if _, err = os.Stat(manifest + ".expire"); err == nil {
			// The open sessions have rested long enough.
			f.server.browser.sessions.SetAccountIdle(time.Nanosecond)
			_ = os.Remove(manifest + ".expire")
		}
		if _, err = os.Stat(manifest + ".renew"); err == nil {
			f.server.browser.sessions.SetAccountIdle(5 * time.Minute)
			_ = os.Remove(manifest + ".renew")
		}
		if time.Since(last) > time.Second {
			last = time.Now()
			write() // codes age while the browser looks around
		}
		if _, err = os.Stat(manifest + ".stop"); err == nil {
			return
		}
	}
	t.Error("the browser did not end")
}
