package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"ur-backupos/internal/spool"
	"ur-backupos/internal/sysupdate"
	"ur-backupos/internal/updatesource"
)

// releasePage serves one version in parts of ten bytes.
type releasePage struct {
	mu    sync.Mutex
	name  string
	files map[string]string
	asked []string
}

type memoryPart struct {
	strings.Builder
	done func(string)
}

func (m *memoryPart) Close() error { m.done(m.String()); return nil }

func (p *releasePage) publish(t *testing.T, name string, version int64, data string) {
	t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	p.name, p.files = name, map[string]string{}
	p.add(t, sysupdate.Release{Name: name, Version: version}, data)
}

func (p *releasePage) add(t *testing.T, r sysupdate.Release, data string) {
	t.Helper()
	list, err := sysupdate.Split(strings.NewReader(data), r, 10, func(part string) (io.WriteCloser, error) {
		return &memoryPart{done: func(s string) { p.files[part] = s }}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := list.Encode()
	p.files[sysupdate.PartListName(list.Name, list.Base)] = string(encoded)
}

func (p *releasePage) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if strings.HasPrefix(r.URL.Path, "/api/") {
		var out []map[string]any
		if p.name != "" {
			var assets []map[string]any
			for name := range p.files {
				assets = append(assets, map[string]any{"name": name})
			}
			out = append(out, map[string]any{"tag_name": sysupdate.Tag(p.name), "prerelease": sysupdate.ChannelOf(p.name) == sysupdate.Dev, "assets": assets})
		}
		_ = json.NewEncoder(w).Encode(out)
		return
	}
	name := filepath.Base(r.URL.Path)
	data, ok := p.files[name]
	if !ok {
		http.NotFound(w, r)
		return
	}
	if strings.Contains(name, ".ubos.") {
		p.asked = append(p.asked, name[len(name)-2:])
	}
	_, _ = io.WriteString(w, data)
}

func (p *releasePage) change(part, data string) (old string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	name := "ur-backupos-" + p.name + ".ubos." + part
	old, p.files[name] = p.files[name], data
	return old
}

func (p *releasePage) loads() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := strings.Join(p.asked, " ")
	p.asked = nil
	return out
}

type searchLab struct {
	*updateSearch
	page  *releasePage
	clock time.Time
	asked int
	busy  bool
	here  int64
	unfit int64
}

func newSearchLab(t *testing.T) *searchLab {
	t.Helper()
	page := &releasePage{}
	srv := httptest.NewServer(page)
	t.Cleanup(srv.Close)
	h := &updateHandoff{dir: t.TempDir(), bootID: "b", system: sysupdate.System{Name: "1.0.1", Version: 1}, free: func(string) (uint64, error) { return 1 << 40, nil }}
	s, err := newUpdateSearch(filepath.Join(t.TempDir(), "source"), h)
	if err != nil {
		t.Fatal(err)
	}
	l := &searchLab{updateSearch: s, page: page, clock: time.Date(2026, 12, 28, 3, 0, 0, 0, time.UTC)}
	s.now = func() time.Time { return l.clock }
	s.idle = func() bool { return !l.busy }
	s.have = func() int64 { return l.here }
	s.misfit = func() int64 { return l.unfit }
	s.hand = func(context.Context) error { l.asked++; return nil }
	if err = s.choose(searchSettings{Source: updatesource.Source{Address: srv.URL + "/a/b"}}); err != nil {
		t.Fatal(err)
	}
	<-s.wake
	s.asked = ""
	return l
}

func (l *searchLab) look(t *testing.T, asked, download bool, want string) searchState {
	t.Helper()
	if got := reasonOf(l.round(t.Context(), asked, download)); got != want {
		t.Fatal("reason", got, want)
	}
	return l.state()
}

func TestSearchFetchesOnceAndGoesOn(t *testing.T) {
	l := newSearchLab(t)
	const data = "0123456789abcdefghijABCDE"
	l.page.publish(t, "1.0.2", 2, data)
	st := l.look(t, false, false, "")
	if st.List != nil || st.Next.Before(l.clock) || st.Next.After(l.clock.Add(searchSpread)) {
		t.Fatal("the first search is not at once", st)
	}

	// The third part is broken: the first two stay, and it is tried again later.
	good := l.page.change("03", "ABCDX")
	l.clock = st.Next
	st = l.look(t, false, false, "damaged")
	if got := l.page.loads(); got != "01 02 03 03 03" || st.Done != 2 || st.Broken != 1 || !st.Next.Equal(l.clock.Add(searchRetry)) || l.asked != 0 {
		t.Fatal(got, st)
	}
	l.look(t, false, false, "")
	l.clock = st.Next
	st = l.look(t, false, false, "damaged")
	if got := l.page.loads(); got != "03 03 03" || !st.Next.Equal(l.clock.Add(2*searchRetry)) {
		t.Fatal("not later each time", got, st)
	}
	l.page.change("03", good)
	l.clock = st.Next
	st = l.look(t, false, false, "")
	target := filepath.Join(l.h.dir, sysupdate.PackageFile)
	if joined, err := os.ReadFile(target); err != nil || string(joined) != data || l.page.loads() != "03" || l.asked != 1 || st.Handed != 2 || st.Reason != "" {
		t.Fatal(string(joined), err, l.asked, st)
	}

	// Refused by the helper or not: the same package does not come again by itself.
	l.clock = l.clock.Add(48 * time.Hour)
	if st = l.look(t, false, false, ""); l.page.loads() != "" || l.asked != 1 || st.Next.Sub(l.clock) < searchPause-searchSpread/2 || st.Next.Sub(l.clock) > searchPause+searchSpread/2 {
		t.Fatal("fetched again", st)
	}
	if l.look(t, true, true, ""); l.page.loads() != "01 02 03" || l.asked != 2 {
		t.Fatal("not fetched on demand")
	}
	l.here = 2
	if l.look(t, true, true, ""); l.page.loads() != "" {
		t.Fatal("fetched next to the same package")
	}

	// A newer one waits until nothing else is going on.
	l.page.publish(t, "1.0.3", 3, data)
	l.busy = true
	if st = l.look(t, true, false, ""); st.List == nil || st.List.Name != "1.0.3" || l.page.loads() != "" {
		t.Fatal(st)
	}
	l.busy = false
	if l.look(t, false, false, ""); l.asked != 3 {
		t.Fatal("not continued")
	}
	// Installed by now.
	l.h.system.Version = 3
	if st = l.look(t, true, false, ""); st.List != nil || st.Reason != "" {
		t.Fatal(st)
	}
}

func TestSearchSwitchesAndLimits(t *testing.T) {
	l := newSearchLab(t)
	l.page.publish(t, "1.0.2", 2, "0123456789abc")
	set := l.settings()
	set.NoSearch = true
	if err := l.choose(set); err != nil {
		t.Fatal(err)
	}
	l.clock = l.clock.Add(100 * time.Hour)
	l.look(t, false, false, "")
	l.clock = l.clock.Add(100 * time.Hour)
	if st := l.look(t, false, false, ""); !st.At.IsZero() {
		t.Fatal("searched though switched off")
	}
	set.NoSearch, set.NoDownload = false, true
	if err := l.choose(set); err != nil {
		t.Fatal(err)
	}
	if st := l.look(t, true, false, ""); st.List == nil || l.page.loads() != "" {
		t.Fatal("fetched though switched off")
	}
	free := l.h.free
	l.h.free = func(string) (uint64, error) { return uploadReserve + 12, nil }
	if l.look(t, true, true, "room"); l.page.loads() != "" {
		t.Fatal("fetched without room")
	}
	l.h.free = free

	// Another source takes nothing over from the old one.
	other := searchSettings{Source: updatesource.Source{Address: "http://127.0.0.1:1/a/b"}}
	if err := l.choose(other); err != nil {
		t.Fatal(err)
	}
	if st := l.state(); st.List != nil {
		t.Fatal(st)
	}
	if st := l.look(t, true, false, "connect"); st.Failed != 1 || !st.Next.Equal(l.clock.Add(searchRetry)) {
		t.Fatal(st)
	}
	// Settings that cannot be read lead nowhere on their own.
	if err := os.WriteFile(filepath.Join(l.dir, searchSettingsFile), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if set := l.settings(); !set.NoSearch || !set.NoDownload || set.Address != updatesource.Default {
		t.Fatal(set)
	}
	// Nothing is written during the trial of a new version.
	l.h.system.Version = 1
	data, _ := json.Marshal(sysupdate.Status{Action: sysupdate.ActionStart, State: sysupdate.Trying, BootID: "before", At: time.Now()})
	if err := os.WriteFile(filepath.Join(l.h.dir, sysupdate.StatusFile), data, 0o600); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(filepath.Join(l.dir, searchStateFile))
	l.look(t, true, true, "")
	if after, _ := os.ReadFile(filepath.Join(l.dir, searchStateFile)); string(after) != string(before) {
		t.Fatal("searched during the trial")
	}
}

func TestSearchPrefersTheSmallPackage(t *testing.T) {
	l := newSearchLab(t)
	l.page.publish(t, "1.0.2", 2, "the complete package")
	small := sysupdate.Release{Name: "1.0.2", Version: 2, Base: &sysupdate.Base{Name: "1.0.0"}}
	l.page.add(t, small, "for others")
	small.Base = &sysupdate.Base{Name: "1.0.1"}
	l.page.add(t, small, "small one")
	joined := func() string {
		data, err := os.ReadFile(filepath.Join(l.h.dir, sysupdate.PackageFile))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	if st := l.look(t, true, false, ""); st.List.Base != "1.0.1" || joined() != "small one" || st.Handed != 2 {
		t.Fatal(st, joined())
	}
	// The helper finds other files than expected: the complete one comes at once.
	l.unfit = 2
	if st := l.look(t, false, false, ""); st.List.Base != "" || joined() != "the complete package" || st.Handed != 2 || l.asked != 2 {
		t.Fatal(st, joined())
	}
	l.page.loads()
	if st := l.look(t, true, true, ""); st.List.Base != "" || joined() != "the complete package" {
		t.Fatal("small again", st)
	}
	l.unfit = 0
	l.h.system.Version, l.h.system.Name = 2, "1.0.2"
	l.page.publish(t, "1.0.3", 3, "the complete package")
	small.Name, small.Version, small.Base = "1.0.3", 3, &sysupdate.Base{Name: "1.0.2"}
	l.page.add(t, small, "small one")
	if st := l.look(t, true, false, ""); st.List.Base != "1.0.2" || joined() != "small one" {
		t.Fatal("not small after the next version", st)
	}
}

func TestSearchThroughTheConsole(t *testing.T) {
	page := &releasePage{}
	srv := httptest.NewServer(page)
	defer srv.Close()
	page.publish(t, "1.0.2", 2, "0123456789abc")
	l, set := updateDirs(t)
	dir := filepath.Join(t.TempDir(), "source")
	f := browserFixtureWithConfig(t, false, false, func(c *Config) { set(c); c.UpdateSourceDir = dir })
	l.boot = f.server.browser.updates.bootID
	admin := catalogBrowserLogin(t, f, "admin")
	call := func(method, path string, extra ...string) (int, string) {
		t.Helper()
		var form url.Values
		if method == "POST" {
			form = url.Values{"csrf": {admin.csrf}}
			for i := 0; i < len(extra); i += 2 {
				form.Set(extra[i], extra[i+1])
			}
		}
		return catalogBrowserCall(t, f, admin, method, path, form)
	}
	const at = "/admin/system/updates"
	if _, body := call("GET", at); !strings.Contains(body, updatesource.Default) || !strings.Contains(body, "Never") || !strings.Contains(body, "Do not check the certificate") {
		t.Fatal(body)
	}
	if code, body := call("POST", at+"/source", "source", "http://example.org/a/b"); code != 422 || !strings.Contains(body, "address is invalid") {
		t.Fatal(code, body)
	}
	if code, body := call("POST", at+"/source", "source", srv.URL+"/a/b", "search", "on", "download", "on", "insecure", "on"); code != 303 {
		t.Fatal(code, body)
	}
	if _, body := call("GET", at); !strings.Contains(body, srv.URL) || strings.Contains(body, "Do not check the certificate") {
		t.Fatal(body)
	}
	if code, _ := call("POST", at+"/search"); code != 303 {
		t.Fatal(code)
	}
	waitFor(t, "the package", func() bool {
		r := l.request()
		return r.Action == sysupdate.ActionCheck && r.Actor == searchActor
	})
	if data, err := os.ReadFile(filepath.Join(l.dir, sysupdate.PackageFile)); err != nil || string(data) != "0123456789abc" {
		t.Fatal(string(data), err)
	}
	if code, _ := call("POST", at+"/download"); code != 409 {
		t.Fatal("next to the check", code)
	}
	l.answer(sysupdate.ActionCheck, sysupdate.Failed, "signature", l.boot)
	// The worker still notes what it handed over.
	waitFor(t, "the refusal", func() bool {
		_, body := call("GET", at)
		return strings.Contains(body, "updates/download") && strings.Contains(body, "signature is invalid") && strings.Contains(body, "1.0.2")
	})
	l.answer(sysupdate.ActionCheck, sysupdate.Checked, "", l.boot)
	if _, body := call("GET", at); strings.Contains(body, "updates/download") || !strings.Contains(body, "updates/prepare") {
		t.Fatal(body)
	}
	if _, body := call("GET", "/admin/overview"); !strings.Contains(body, "New version 1.0.2") {
		t.Fatal(body)
	}
	_, audit := call("GET", "/admin/audit")
	if !strings.Contains(audit, "Update: source and search changed") {
		t.Fatal(audit)
	}
	auditor := catalogBrowserLogin(t, f, "auditor")
	for _, step := range []string{"/search", "/download", "/source"} {
		if code, _ := catalogBrowserCall(t, f, auditor, "POST", at+step, url.Values{"csrf": {auditor.csrf}, "source": {updatesource.Default}}); code != 403 {
			t.Fatal("open to other roles", step, code)
		}
	}
	if _, body := catalogBrowserCall(t, f, auditor, "GET", "/admin/overview", nil); strings.Contains(body, "New version 1.0.2") {
		t.Fatal("told to other roles")
	}
}

func TestUploadJoinsTheParts(t *testing.T) {
	name := func(i int) string { return fmt.Sprintf("ur-backupos-1.0.2.ubos.%02d", i) }
	u := fileUpload{dir: t.TempDir(), file: "package.ubos", parts: true, limit: 100, free: func(string) (uint64, error) { return 1 << 40, nil }}
	send := func(u fileUpload, names ...string) error {
		fields := []uploadField{{name: "csrf", value: "x"}}
		for i, n := range names {
			fields = append(fields, uploadField{"package", n, fmt.Sprint("part", i)})
		}
		var err error
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, err = u.receive(w, r, func(string) bool { return true })
		}))
		defer srv.Close()
		kind, body := uploadBody(fields...)
		res, e := http.Post(srv.URL, kind, strings.NewReader(string(body)))
		if e != nil {
			t.Fatal(e)
		}
		res.Body.Close()
		return err
	}
	if err := send(u, name(1), name(2), name(3)); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(u.target()); string(data) != "part0part1part2" {
		t.Fatal(string(data))
	}
	for _, bad := range [][]string{{name(2)}, {name(2), name(1)}, {name(1), name(3)}, {name(1), "ur-backupos-1.0.3.ubos.02"}, {"a.ubos", "b.ubos"}, {name(1), "x"}} {
		if err := send(u, bad...); err != errUploadParts {
			t.Fatal(bad, err)
		}
		if left, _ := os.ReadDir(u.dir); len(left) != 0 {
			t.Fatal("left something behind", bad)
		}
	}
	u.parts = false
	if err := send(u, name(1), name(2)); err != errUploadForm {
		t.Fatal(err)
	}
}

// syntheticSearch is a source that found a version and then went away.
func syntheticSearch(t *testing.T) string {
	t.Helper()
	page := &releasePage{}
	page.publish(t, "1.0.3", 3, "0123456789abc")
	list, err := sysupdate.ParsePartList([]byte(page.files[sysupdate.PartListName("1.0.3", "")]))
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "source")
	at := time.Now().UTC()
	st := searchState{Format: searchFormat, Source: "https://127.0.0.1:1/a/b", At: at, Next: at.Add(time.Hour), Reason: "connect", Failed: 1, Tag: "v1.0.3", List: &list}
	set := searchSettings{Format: searchFormat, Source: updatesource.Source{Address: st.Source}}
	if err := errors.Join(os.Mkdir(dir, 0o700), spool.Write(filepath.Join(dir, searchSettingsFile), set, 0o600), spool.Write(filepath.Join(dir, searchStateFile), st, 0o600)); err != nil {
		t.Fatal(err)
	}
	return dir
}

// A click shows at once, a second one starts nothing, and what was stopped
// goes on only after another click.
func TestSearchIsVisibleFromTheClickAndCanBeStopped(t *testing.T) {
	l := newSearchLab(t)
	l.page.publish(t, "1.0.2", 2, "0123456789abcdefghijklm")
	at := func() string { l.mu.Lock(); defer l.mu.Unlock(); return l.at() }
	if !l.ask(false) || at() != "search" || !l.ask(false) || l.ask(true) || len(l.wake) != 1 {
		t.Fatal("click not visible or doubled", at())
	}
	if err := l.pause(); err != nil || at() != "" || len(l.wake) != 0 || l.take(true, func() {}) {
		t.Fatal("called off before it began", at())
	}

	// The transfer waits at the helper's door, so it can be stopped there.
	started := make(chan struct{}, 1)
	hold := true
	l.h.free = func(string) (uint64, error) {
		if hold {
			started <- struct{}{}
			for at() != "" && l.state().Paused == 0 {
				time.Sleep(time.Millisecond)
			}
		}
		return 1 << 40, nil
	}
	ctx, end := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); l.watch(ctx, 5*time.Millisecond, func(m string) { t.Error(m) }) }()
	defer func() { end(); <-done }()
	l.ask(false)
	<-started
	l.mu.Lock()
	auto := l.auto
	l.mu.Unlock()
	if at() != "download" || !auto || !l.ask(false) || !l.ask(true) || len(l.wake) != 0 {
		t.Fatal("transfer after the search", at(), auto)
	}
	if err := l.pause(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the stop", func() bool { return at() == "" })
	time.Sleep(50 * time.Millisecond) // several rounds
	if st := l.state(); st.Paused != 2 || st.Handed != 0 || st.Reason != "" || l.asked != 0 {
		t.Fatal("went on by itself", st)
	}
	hold = false
	if !l.ask(true) {
		t.Fatal("cannot go on")
	}
	waitFor(t, "the package", func() bool { return l.state().Handed == 2 })
	if st := l.state(); st.Paused != 0 {
		t.Fatal(st)
	}
}
