package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/spool"
	"ur-backupos/internal/sysupdate"
	"ur-backupos/internal/updatesource"
)

// Development-only fixture of tools/browser-update-check.cjs: a slow synthetic
// source and a synthetic helper. No system is changed.
func TestBrowserUpdateLiveFixture(t *testing.T) {
	manifest := os.Getenv("URBACKUPOS_BROWSER_UPDATE_FIXTURE")
	if manifest == "" {
		t.Skip("explicit browser fixture not selected")
	}
	if !filepath.IsAbs(manifest) {
		t.Fatal("absolute manifest path required")
	}
	page := &releasePage{}
	page.publish(t, "1.0.2", 2, strings.Repeat("the complete package", 45))
	page.add(t, sysupdate.Release{Name: "1.0.2", Version: 2, Base: &sysupdate.Base{Name: "1.0.1"}}, strings.Repeat("small one!", 60))
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		wait := 250 * time.Millisecond
		if strings.HasPrefix(r.URL.Path, "/api/") {
			wait = 6 * time.Second
		}
		select {
		case <-r.Context().Done():
			return
		case <-time.After(wait):
		}
		page.ServeHTTP(w, r)
	}))
	t.Cleanup(source.Close)
	dir := filepath.Join(t.TempDir(), "source")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	set := searchSettings{Format: searchFormat, NoSearch: true, Source: updatesource.Source{Address: source.URL + "/a/b"}}
	if err := spool.Write(filepath.Join(dir, searchSettingsFile), set, 0o600); err != nil {
		t.Fatal(err)
	}
	l, with := updateDirs(t)
	putJSON(t, filepath.Join(systemShare, "update-root-dev.json"), 1)
	f := browserFixtureWithConfig(t, false, false, func(c *Config) { with(c); c.UpdateSourceDir = dir })
	l.boot = f.server.browser.updates.bootID
	stop, done := make(chan struct{}), make(chan struct{})
	t.Cleanup(func() { close(stop); <-done })
	go func() {
		defer close(done)
		var last time.Time
		for {
			select {
			case <-stop:
				return
			case <-time.After(200 * time.Millisecond):
			}
			r := l.request()
			if r.Action == "" || !r.At.After(last) {
				continue
			}
			last = r.At
			if want, ok := strings.CutPrefix(r.Action, "channel-"); ok {
				select {
				case <-stop:
					return
				case <-time.After(3 * time.Second):
				}
				putJSON(t, filepath.Join(l.dir, sysupdate.ChannelFile), sysupdate.ChannelStatus{Channel: want, Asked: want, Actor: "bootstrap-admin", At: time.Now().UTC()})
				continue
			}
			result := map[string]string{sysupdate.ActionCheck: sysupdate.Checked, sysupdate.ActionPrepare: sysupdate.Prepared}[r.Action]
			if result == "" {
				continue // the restart is played by the browser
			}
			select {
			case <-stop:
				return
			case <-time.After(5 * time.Second):
			}
			l.answer(r.Action, result, "", l.boot)
		}
	}()
	writeLiveBrowserFixture(t, f, manifest)
}
