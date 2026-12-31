package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/state"
	"ur-backupos/internal/sysupdate"
	"ur-backupos/internal/updatesource"
)

func putJSON(t *testing.T, path string, v any) {
	t.Helper()
	data, err := json.Marshal(v)
	if err == nil {
		err = os.WriteFile(path, data, 0o600)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func setChannel(t *testing.T, dir, channel string) {
	t.Helper()
	putJSON(t, filepath.Join(dir, sysupdate.ChannelFile), sysupdate.ChannelStatus{Channel: channel, Asked: channel, Actor: "admin", At: time.Now().UTC()})
}

func TestSearchByChannel(t *testing.T) {
	l := newSearchLab(t)
	l.h.system.Name, l.h.system.Version = "0.9.2", 20000
	l.page.publish(t, "0.9.3-dev.4", 20004, "a build")
	if st := l.look(t, true, false, ""); st.List != nil || l.asked != 0 {
		t.Fatal("build offered to a stable system", st)
	}
	setChannel(t, l.h.dir, sysupdate.Dev)
	st := l.look(t, true, false, "")
	if st.List == nil || st.Tag != "appliance-0.9.3-dev.4" || l.asked != 1 || st.Next.After(l.clock.Add(devPause+devSpread)) {
		t.Fatal(st)
	}
	// A failure is not repeated later and later there.
	l.page.publish(t, "0.9.3-dev.5", 20005, "0123456789")
	good := l.page.change("01", "damaged!!!")
	for range 4 {
		if st = l.look(t, true, false, "damaged"); st.Next.After(l.clock.Add(searchRetry)) {
			t.Fatal(st)
		}
	}
	l.page.change("01", good)
	// What was found does not outlive the channel.
	setChannel(t, l.h.dir, sysupdate.Stable)
	if st = l.state(); st.List != nil {
		t.Fatal(st)
	}
	// The way back: from a build to the stable version before it.
	l.h.system.Name, l.h.system.Version, l.here, l.asked = "0.9.3-dev.4", 20004, 20005, 0
	l.page.publish(t, "0.9.2", 20000, "stable")
	if st = l.look(t, true, false, ""); st.List == nil || st.List.Name != "0.9.2" || l.asked != 1 {
		t.Fatal("not offered", st)
	}
	setChannel(t, l.h.dir, sysupdate.Dev)
	if st = l.look(t, true, false, ""); st.List != nil {
		t.Fatal("back without leaving the channel", st)
	}
}

func buildFixture(t *testing.T) (*browserFixture, *updateLab) {
	t.Helper()
	l, set := updateDirs(t)
	putJSON(t, filepath.Join(systemShare, "release.json"), map[string]any{"version": 20000, "name": "0.9.2", "minimum_version": 1})
	putJSON(t, filepath.Join(systemShare, "update-root-dev.json"), 1)
	f := browserFixtureWithConfig(t, false, false, func(c *Config) { set(c); c.UpdateSourceDir = filepath.Join(t.TempDir(), "source") })
	l.boot = f.server.browser.updates.bootID
	return f, l
}

func (l *updateLab) build(action, state, reason, actor string, n int64) {
	l.t.Helper()
	name, number, _ := sysupdate.DevBuild("0.9.3", 30000, int(n))
	putJSON(l.t, filepath.Join(l.dir, "status.json"), sysupdate.Status{Action: action, Actor: actor, State: state, Reason: reason, BootID: l.boot, At: time.Now().UTC(), Release: &sysupdate.Release{Name: name, Version: number}})
}

func TestBuildsInstallThemselves(t *testing.T) {
	f, l := buildFixture(t)
	b, store := f.server.browser, f.server.state
	step := func(want bool) {
		t.Helper()
		if moved, err := b.nextBuild(t.Context()); moved != want || err != nil {
			t.Fatal(moved, err)
		}
	}
	quiet := func(what string) {
		t.Helper()
		step(false)
		if r := l.request(); r.Action != "" || store.IntakeHeld() {
			t.Fatal(what, r)
		}
	}
	on := func(on bool) {
		t.Helper()
		if err := b.search.saveAuto(func(a *autoState) { a.On = on }); err != nil {
			t.Fatal(err)
		}
	}
	l.build(sysupdate.ActionCheck, sysupdate.Checked, "", searchActor, 1)
	setChannel(t, l.dir, sysupdate.Dev)
	quiet("off by default")
	on(true)
	setChannel(t, l.dir, sysupdate.Stable)
	quiet("on a stable system")
	setChannel(t, l.dir, sysupdate.Dev)
	l.build(sysupdate.ActionCheck, sysupdate.Checked, "", "bootstrap-admin", 1)
	quiet("uploaded by a person")
	l.build(sysupdate.ActionPrepare, sysupdate.Prepared, "", "bootstrap-admin", 1)
	quiet("prepared by a person")

	l.build(sysupdate.ActionCheck, sysupdate.Checked, "", searchActor, 1)
	step(true)
	if r := l.request(); r.Action != sysupdate.ActionPrepare || r.Actor != autoActor {
		t.Fatal(r)
	}
	quiet("before the answer")
	l.build(sysupdate.ActionPrepare, sysupdate.Prepared, "", autoActor, 1)
	claim, err := store.ClaimNext(t.Context(), time.Now().UTC(), 8, 10*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	step(true)
	if !store.IntakeHeld() {
		t.Fatal("new jobs may start")
	}
	time.Sleep(1200 * time.Millisecond)
	if r := l.request(); r.Action != "" {
		t.Fatal("did not wait for the job", r)
	}
	if err := store.Resolve(t.Context(), claim, time.Now().UTC(), state.Outcome{JobID: claim.ID, ExecutionID: claim.ExecutionID, Status: state.Committed, Reference: strings.Repeat("a", 64), Quiescent: true}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the start", func() bool {
		r := l.request()
		return r.Action == sysupdate.ActionStart && r.Actor == autoActor
	})
	l.build(sysupdate.ActionStart, sysupdate.Failed, "busy", autoActor, 1)
	waitFor(t, "the jobs", func() bool { return !store.IntakeHeld() })
	quiet("at once after a busy system")

	// It came back: never again by itself, also if the package returns.
	l.build(sysupdate.ActionStart, sysupdate.Returned, "", autoActor, 1)
	quiet("returned")
	l.build(sysupdate.ActionCheck, sysupdate.Checked, "", searchActor, 1)
	quiet("a second attempt")
	// So does one that a person had started.
	l.build(sysupdate.ActionStart, sysupdate.Returned, "", "bootstrap-admin", 2)
	quiet("returned")
	l.build(sysupdate.ActionCheck, sysupdate.Checked, "", searchActor, 2)
	quiet("a second attempt")
	l.build(sysupdate.ActionCheck, sysupdate.Checked, "", searchActor, 3)
	step(true)

	admin := catalogBrowserLogin(t, f, "admin")
	waitFor(t, "the ledger", func() bool {
		_, audit := catalogBrowserCall(t, f, admin, "GET", "/admin/audit", nil)
		return strings.Contains(audit, autoActor) && strings.Contains(audit, "Update: start") && strings.Contains(audit, "0.9.3.dev.1")
	})
}

func TestChannelChoice(t *testing.T) {
	f, l := buildFixture(t)
	b := f.server.browser
	admin := catalogBrowserLogin(t, f, "admin")
	page := &releasePage{}
	srv := httptest.NewServer(page)
	defer srv.Close()
	page.publish(t, "0.9.3-dev.1", 20001, "0123456789")
	if err := b.search.choose(searchSettings{Source: updatesource.Source{Address: srv.URL + "/a/b"}}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the first search", func() bool {
		b.search.mu.Lock()
		defer b.search.mu.Unlock()
		return b.search.at() == "" && !b.search.state().At.IsZero()
	})
	now := time.Now().UTC().Add(-time.Second)
	ask := func(action string) {
		t.Helper()
		if err := b.updates.send(action, "bootstrap-admin", now); err != nil {
			t.Fatal(err)
		}
	}
	ask(sysupdate.ActionDev)
	if b.searchIdle() || b.updates.channel() != sysupdate.Stable {
		t.Fatal("nothing waits for the answer")
	}
	if r := l.request(); r.Action != sysupdate.ActionDev {
		t.Fatal(r)
	}
	putJSON(t, filepath.Join(l.dir, sysupdate.ChannelFile), sysupdate.ChannelStatus{Channel: sysupdate.Dev, Asked: sysupdate.Dev, Actor: "bootstrap-admin", At: time.Now().UTC()})
	// The new channel is searched at once.
	waitFor(t, "the build", func() bool { r := l.request(); return r.Action == sysupdate.ActionCheck && r.Actor == searchActor })
	l.build(sysupdate.ActionCheck, sysupdate.Checked, "", searchActor, 1)

	// A refusal is recorded under what was asked for.
	now = time.Now().UTC().Add(-time.Second)
	ask(sysupdate.ActionStable)
	putJSON(t, filepath.Join(l.dir, sysupdate.ChannelFile), sysupdate.ChannelStatus{Channel: sysupdate.Dev, Asked: sysupdate.Stable, Actor: "bootstrap-admin", At: time.Now().UTC(), Reason: "busy"})
	waitFor(t, "the ledger", func() bool {
		_, audit := catalogBrowserCall(t, f, admin, "GET", "/admin/audit", nil)
		return strings.Contains(audit, "development builds allowed") && strings.Contains(audit, "stable versions only") && b.searchIdle()
	})
	// No answer at all.
	now = time.Now().UTC().Add(-2 * updateAnswer)
	ask(sysupdate.ActionStable)
	waitFor(t, "the end of the wait", b.searchIdle)
	if b.updates.channel() != sysupdate.Dev {
		t.Fatal("changed without an answer")
	}
}

func TestChannelStepAsksForTheProof(t *testing.T) {
	f, l := buildFixture(t)
	b := f.server.browser
	call := func(manage bool, step string, form url.Values) int {
		r := httptest.NewRequestWithContext(context.Background(), "POST", "/", nil)
		r.TLS, r.PostForm = nil, form
		v := browserView{CanManage: manage}
		v.Principal.ID = "bootstrap-admin"
		status, _ := b.channelStep(r, state.VaultCaller{}, v, step)
		return status
	}
	dev := url.Values{"channel": {sysupdate.Dev}}
	for name, c := range map[string]struct{ got, want int }{
		"no right": {call(false, "channel", dev), http.StatusForbidden},
		"unknown":  {call(true, "channel", url.Values{"channel": {"nightly"}}), http.StatusBadRequest},
		"no proof": {call(true, "channel", dev), http.StatusUnauthorized},
		"auto":     {call(true, "auto", url.Values{"auto": {"on"}}), http.StatusUnauthorized},
	} {
		if c.got != c.want {
			t.Error(name, c.got)
		}
	}
	if err := os.Remove(filepath.Join(systemShare, "update-root-dev.json")); err != nil {
		t.Fatal(err)
	}
	if got := call(true, "channel", dev); got != http.StatusConflict {
		t.Error("image without the key", got)
	}
	if l.request().Action != "" || b.search.autoState().On {
		t.Error("changed")
	}
}

func TestChannelOnThePage(t *testing.T) {
	f, l := buildFixture(t)
	b := f.server.browser
	admin := catalogBrowserLogin(t, f, "admin")
	call := func(method, path string, form url.Values) (int, string) {
		if form != nil {
			form.Set("csrf", admin.csrf)
		}
		return catalogBrowserCall(t, f, admin, method, "/admin/system/updates"+path, form)
	}
	see := func(want []string, not ...string) {
		t.Helper()
		_, page := call("GET", "", nil)
		for _, s := range want {
			if !strings.Contains(page, s) {
				t.Errorf("missing %q", s)
			}
		}
		for _, s := range not {
			if strings.Contains(page, s) {
				t.Errorf("shown %q", s)
			}
		}
	}
	const (
		choice, auto = `action="/admin/system/updates/channel"`, `action="/admin/system/updates/auto"`
		stable, dev  = "<dt>Current channel</dt><dd>Stable</dd>", "<dt>Current channel</dt><dd>Dev</dd>"
		waiting      = "<p>The channel is being changed.</p>"
		devChosen    = `value="dev" checked`
	)
	english := func(reason string) string { return browserView{Language: "en"}.Text(updateReason(reason)) }
	see([]string{stable, choice, "Search every day"}, auto, waiting, devChosen)
	// An image without the key only knows stable versions.
	key := filepath.Join(systemShare, "update-root-dev.json")
	if err := os.Remove(key); err != nil {
		t.Fatal(err)
	}
	see([]string{stable}, choice, auto, `value="dev"`)
	if code, _ := call("POST", "/channel", url.Values{"channel": {"dev"}}); code != http.StatusConflict {
		t.Fatal(code)
	}
	putJSON(t, key, 1)
	if code, _ := call("POST", "/channel", url.Values{"channel": {"dev"}}); code != http.StatusSeeOther || l.request().Action != sysupdate.ActionDev {
		t.Fatal(code)
	}
	see([]string{stable, waiting, devChosen, auto})
	refused := func(channel, asked, reason string) {
		putJSON(t, filepath.Join(l.dir, sysupdate.ChannelFile), sysupdate.ChannelStatus{Channel: channel, Asked: asked, Actor: "bootstrap-admin", At: time.Now().UTC(), Reason: reason})
	}
	refused(sysupdate.Stable, sysupdate.Dev, "busy")
	see([]string{stable, english("busy")}, waiting, auto, devChosen)
	// The answer is on the page, so the next change is possible at once.
	if code, _ := call("POST", "/channel", url.Values{"channel": {"dev"}}); code != http.StatusSeeOther {
		t.Fatal("still waiting for an answer that is there", code)
	}
	setChannel(t, l.dir, sysupdate.Dev)
	see([]string{dev, devChosen, auto, "Search every few minutes"}, waiting, `name="auto" value="on" checked`)
	if code, _ := call("POST", "/auto", url.Values{"auto": {"on"}}); code != http.StatusSeeOther || !b.search.autoState().On {
		t.Fatal(code)
	}
	see([]string{`name="auto" value="on" checked`})
	if code, _ := call("POST", "/auto", url.Values{}); code != http.StatusSeeOther || b.search.autoState().On {
		t.Fatal(code)
	}
	// The way back stays open without the key.
	if err := os.Remove(key); err != nil {
		t.Fatal(err)
	}
	see([]string{dev, choice})
	waitFor(t, "the end of the search", b.searchIdle)
	if err := b.updates.send(sysupdate.ActionStable, "bootstrap-admin", time.Now().UTC().Add(-2*updateAnswer)); err != nil {
		t.Fatal(err)
	}
	refused(sysupdate.Dev, sysupdate.Dev, "")
	b.updates.mu.Lock()
	b.updates.asked.At = time.Now().UTC().Add(time.Hour)
	b.updates.mu.Unlock()
	b.updates.chosen(time.Now().UTC().Add(2 * time.Hour))
	see([]string{dev, english("silent")}, waiting)
}

// With accounts both forms ask for the code of the app, and each one keeps
// what was chosen if the code is wrong.
func TestChannelFormsNeedTheCode(t *testing.T) {
	l, set := updateDirs(t)
	putJSON(t, filepath.Join(systemShare, "update-root-dev.json"), 1)
	setChannel(t, l.dir, sysupdate.Dev)
	f, origin, secret := accountFixture(t, func(c *Config) { set(c); c.UpdateSourceDir = filepath.Join(t.TempDir(), "source") })
	l.boot = f.server.browser.updates.bootID
	chef := newAccountBrowser(t, f, origin)
	waitFor(t, "the console", func() bool {
		r, err := chef.client.Get(origin + "/admin/login")
		if err == nil {
			r.Body.Close()
		}
		return err == nil
	})
	if code, _ := chef.do("POST", "/admin/login", url.Values{"username": {"chef"}, "password": {"ein eigenes passwort"}, "code": {totpCode(t, secret, time.Now().Add(-30*time.Second))}}); code != 303 {
		t.Fatal("login", code)
	}
	if _, page := chef.do("GET", "/admin/system/updates", nil); strings.Count(page, `id="channel-code"`) != 1 || strings.Count(page, `id="auto-code"`) != 1 {
		t.Fatal(page)
	}
	code, page := chef.do("POST", "/admin/system/updates/channel", url.Values{"channel": {"stable"}, "code": {"000000"}})
	if code != 401 || l.request().Action != "" || !strings.Contains(page, `value="stable" checked`) {
		t.Fatal(code, l.request())
	}
	code, page = chef.do("POST", "/admin/system/updates/auto", url.Values{"auto": {"on"}, "code": {""}})
	if code != 401 || f.server.browser.search.autoState().On || !strings.Contains(page, `name="auto" value="on" checked`) {
		t.Fatal(code)
	}
	if code, _ = chef.do("POST", "/admin/system/updates/channel", url.Values{"channel": {"stable"}, "code": {totpCode(t, secret, time.Now())}}); code != 303 || l.request().Action != sysupdate.ActionStable {
		t.Fatal(code)
	}
}

// A build that is ready, or came back, is no longer offered once its channel
// was left: the helper would refuse it.
func TestLeftChannelOffersNoBuild(t *testing.T) {
	f, l := buildFixture(t)
	admin := catalogBrowserLogin(t, f, "admin")
	for _, c := range []struct{ action, state, step string }{
		{sysupdate.ActionCheck, sysupdate.Checked, "prepare"},
		{sysupdate.ActionPrepare, sysupdate.Prepared, "start"},
		{sysupdate.ActionStart, sysupdate.Returned, "start"},
	} {
		l.build(c.action, c.state, "", "bootstrap-admin", 1)
		for channel, want := range map[string]bool{sysupdate.Dev: true, sysupdate.Stable: false} {
			setChannel(t, l.dir, channel)
			if _, page := catalogBrowserCall(t, f, admin, "GET", "/admin/system/updates", nil); strings.Contains(page, `action="/admin/system/updates/`+c.step+`"`) != want {
				t.Error(c.state, channel, "offered:", !want)
			}
		}
		setChannel(t, l.dir, sysupdate.Stable)
		if code, _ := catalogBrowserCall(t, f, admin, "POST", "/admin/system/updates/"+c.step, url.Values{"csrf": {admin.csrf}}); code != http.StatusConflict || l.request().Action != "" {
			t.Error(c.state, code)
		}
	}
}
