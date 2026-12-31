package server

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"ur-backupos/internal/configbackup"
	"ur-backupos/internal/spool"
)

// TestBrowserFeedbackLiveFixture serves the pages that hand a change to a root
// helper. The synthetic helpers take a few seconds: the firewall one accepts
// the first request and refuses the second, the one for the configuration
// fails. No rule of this machine is touched.
func TestBrowserFeedbackLiveFixture(t *testing.T) {
	manifest := os.Getenv("URBACKUPOS_BROWSER_FEEDBACK_FIXTURE")
	if manifest == "" {
		t.Skip("explicit browser fixture not selected")
	}
	if !filepath.IsAbs(manifest) {
		t.Fatal("absolute manifest path required")
	}
	var dirs [2]string
	for i := range dirs {
		dirs[i] = t.TempDir()
		if err := os.Chmod(dirs[i], 0o700); err != nil {
			t.Fatal(err)
		}
	}
	firewall, config := dirs[0], dirs[1]
	f := browserFixtureWithConfig(t, false, false, func(c *Config) {
		c.FirewallSpoolDir, c.ConfigDir, c.ConfigSpoolDir = firewall, config, config
	})
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	t.Cleanup(func() { stop(); <-done })
	go func() {
		defer close(done)
		accepted := firewallStatus{State: "default"}
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(200 * time.Millisecond):
			}
			var asked firewallRequest
			if info, err := os.Stat(filepath.Join(firewall, "request.json")); err == nil && time.Since(info.ModTime()) > 4*time.Second && handoffStage(firewall, time.Hour, time.Now()) == handoffWorking && handoffRequest(firewall, &asked) {
				st := accepted
				st.State, st.Error = "failed", "refused"
				if accepted.State == "default" {
					accepted.State, accepted.Policy = "saved", asked.Policy
					st = accepted
				}
				st.Actor, st.At = asked.Actor, time.Now().UTC()
				if err := spool.Write(filepath.Join(firewall, "status.json"), st, 0o644); err != nil {
					t.Error(err)
					return
				}
			}
			var backup configbackup.Request
			data, err := os.ReadFile(filepath.Join(config, "request.json"))
			if err == nil && json.Unmarshal(data, &backup) == nil && time.Since(backup.At) > 4*time.Second && handoffStage(config, time.Hour, time.Now()) == handoffWorking {
				st := configbackup.Status{State: configbackup.Failed, Reason: "content", Actor: backup.Actor, Asked: backup.At, At: time.Now().UTC()}
				if err := spool.Write(filepath.Join(config, "status.json"), st, 0o600); err != nil {
					t.Error(err)
					return
				}
			}
		}
	}()
	writeLiveBrowserFixture(t, f, manifest)
}
