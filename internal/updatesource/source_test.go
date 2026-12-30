package updatesource

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/sysupdate"
)

func TestAddress(t *testing.T) {
	for in, want := range map[string]string{
		Default:                            Default,
		" https://Git.Example.org/a/b/ ":   "https://git.example.org/a/b",
		"https://git.example.org:3000/a/b": "https://git.example.org:3000/a/b",
		"http://192.168.1.20:3000/a/b":     "http://192.168.1.20:3000/a/b",
	} {
		s, err := Parse(in, false)
		if err != nil || s.Address != want {
			t.Fatal(in, s, err)
		}
	}
	for _, in := range []string{"", "git.example.org/a/b", "https://git.example.org", "https://git.example.org/a", "https://git.example.org/a/b/c", "https://u:p@git.example.org/a/b", "https://git.example.org/a/b?x=1", "https://git.example.org/a/..", "https://git.example.org/a/b#c", "http://git.example.org/a/b", "http://8.8.8.8/a/b", "http://[2001:db8::1]/a/b", "file:///a/b", "ftp://192.168.1.20/a/b", "https://git.example.org:99999/a/b", "https://git.example.org/a/%2e%2e"} {
		if s, err := Parse(in, false); err == nil {
			t.Fatal("accepted", in, s)
		}
	}
	if _, err := Parse("http://192.168.1.20/a/b", true); err == nil {
		t.Fatal("no certificate to ignore over http")
	}
}

// gitea serves releases with their files.
type gitea struct {
	releases []map[string]any
	files    map[string]string
	redirect string
	wait     bool
	cut      bool
}

func (g *gitea) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case g.redirect != "":
		http.Redirect(w, r, g.redirect, http.StatusFound)
	case r.URL.Path == "/api/v1/repos/a/b/releases":
		_ = json.NewEncoder(w).Encode(g.releases)
	case strings.HasPrefix(r.URL.Path, "/a/b/releases/download/"):
		data, ok := g.files[strings.TrimPrefix(r.URL.Path, "/a/b/releases/download/")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		if wait := g.wait; wait || g.cut {
			w.Header().Set("Content-Length", "99")
			_, _ = io.WriteString(w, data)
			w.(http.Flusher).Flush()
			if wait {
				<-r.Context().Done()
			}
			return
		}
		_, _ = io.WriteString(w, data)
	default:
		http.NotFound(w, r)
	}
}

func (g *gitea) publish(t *testing.T, name string, version int64, data string, draft, preview bool) {
	t.Helper()
	if g.files == nil {
		g.files = map[string]string{}
	}
	parts := map[string]*bytes.Buffer{}
	l, err := sysupdate.Split(strings.NewReader(data), sysupdate.Release{Name: name, Version: version}, 3, func(n string) (io.WriteCloser, error) {
		parts[n] = &bytes.Buffer{}
		return nopCloser{parts[n]}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	list, _ := l.Encode()
	tag := sysupdate.Tag(name)
	g.files[tag+"/"+sysupdate.PartListName(name, "")] = string(list)
	for n, b := range parts {
		g.files[tag+"/"+n] = b.String()
	}
	g.releases = append(g.releases, map[string]any{"tag_name": tag, "draft": draft, "prerelease": preview, "unknown": 1, "assets": []map[string]any{{"name": "notes.txt"}, {"name": sysupdate.PartListName(name, ""), "browser_download_url": "https://foreign.example/x"}}})
}

type nopCloser struct{ io.Writer }

func (nopCloser) Close() error { return nil }

func open(t *testing.T, s *httptest.Server, insecure bool) *Client {
	t.Helper()
	c, err := Open(Source{s.URL + "/a/b", insecure})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c
}

func TestLatestAndFetch(t *testing.T) {
	g := &gitea{}
	s := httptest.NewServer(g)
	defer s.Close()
	c := open(t, s, false)
	if _, ok, err := c.Latest(t.Context(), "", sysupdate.Stable); ok || err != nil {
		t.Fatal("no release", ok, err)
	}
	g.publish(t, "0.9.2", 2, "old", false, false)
	g.publish(t, "0.10.0", 3, "abcdefgh", false, false)
	g.publish(t, "0.11.0", 4, "preview", false, true)
	g.publish(t, "0.12.0", 5, "draft", true, false)
	g.releases = append(g.releases, map[string]any{"tag_name": "dev-99-abc"}, map[string]any{"tag_name": "v9.9.9"}, map[string]any{"tag_name": "v../x"})
	o, ok, err := c.Latest(t.Context(), "", sysupdate.Stable)
	if err != nil || !ok || o.List.Name != "0.10.0" || o.List.Version != 3 || len(o.List.Parts) != 3 {
		t.Fatal(o, ok, err)
	}
	var all bytes.Buffer
	for i := range o.List.Parts {
		if err = c.Fetch(t.Context(), o, i, &all); err != nil {
			t.Fatal(err)
		}
	}
	if all.String() != "abcdefgh" {
		t.Fatal(all.String())
	}
	g.releases[1]["assets"] = append(g.releases[1]["assets"].([]map[string]any), map[string]any{"name": sysupdate.PartListName("0.10.0", "0.9.2")})
	if _, _, err = c.Latest(t.Context(), "0.9.2", sysupdate.Stable); !errors.Is(err, ErrAnswer) {
		t.Fatal("small package without its list", err)
	}
	complete := g.files["v0.10.0/"+sysupdate.PartListName("0.10.0", "")]
	g.files["v0.10.0/"+sysupdate.PartListName("0.10.0", "0.9.2")] = complete
	if _, _, err = c.Latest(t.Context(), "0.9.2", sysupdate.Stable); !errors.Is(err, ErrAnswer) {
		t.Fatal("complete list under the small name", err)
	}
	if o, _, err = c.Latest(t.Context(), "0.9.1", sysupdate.Stable); err != nil || o.List.Base != "" {
		t.Fatal(o, err)
	}
	second := "v0.10.0/" + o.List.Parts[1].Name
	for _, other := range []string{"deX", "de", "defg", strings.Repeat("d", 1000)} {
		g.files[second] = other
		if err = c.Fetch(t.Context(), o, 1, io.Discard); !errors.Is(err, ErrDamaged) {
			t.Fatal(other, err)
		}
	}
	delete(g.files, second)
	if err = c.Fetch(t.Context(), o, 1, io.Discard); !errors.Is(err, ErrAnswer) {
		t.Fatal(err)
	}
	g.files["v0.10.0/"+sysupdate.PartListName("0.10.0", "")] = `{"format":1}`
	if _, ok, err = c.Latest(t.Context(), "", sysupdate.Stable); ok || !errors.Is(err, ErrAnswer) {
		t.Fatal(ok, err)
	}
	full := errors.New("no space")
	if err = c.Fetch(t.Context(), o, 0, failing{full}); !errors.Is(err, full) {
		t.Fatal(err)
	}
}

type failing struct{ err error }

func (f failing) Write([]byte) (int, error) { return 0, f.err }

func TestRefusals(t *testing.T) {
	g := &gitea{}
	g.publish(t, "0.9.2", 2, "abc", false, false)
	s := httptest.NewTLSServer(g)
	defer s.Close()
	if _, _, err := open(t, s, false).Latest(t.Context(), "", sysupdate.Stable); !errors.Is(err, ErrTLS) {
		t.Fatal("unknown certificate", err)
	}
	c := open(t, s, true)
	o, ok, err := c.Latest(t.Context(), "", sysupdate.Stable)
	if err != nil || !ok {
		t.Fatal(err)
	}
	g.cut = true
	if err = c.Fetch(t.Context(), o, 0, io.Discard); !errors.Is(err, ErrConnect) {
		t.Fatal("cut off", err)
	}
	g.cut, g.wait, c.stall = false, true, 50*time.Millisecond
	if err = c.Fetch(t.Context(), o, 0, io.Discard); !errors.Is(err, ErrConnect) {
		t.Fatal("stalled", err)
	}
	g.wait = false
	reached := false
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
	defer other.Close()
	for _, to := range []string{other.URL, strings.Replace(s.URL, "https", "http", 1), "https://foreign.example/"} {
		g.redirect = to
		if _, _, err = c.Latest(t.Context(), "", sysupdate.Stable); !errors.Is(err, ErrAnswer) || reached {
			t.Fatal("followed", to, err)
		}
	}
	g.redirect = "/loop"
	if _, _, err = c.Latest(t.Context(), "", sysupdate.Stable); !errors.Is(err, ErrAnswer) {
		t.Fatal(err)
	}
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err = c.Latest(ended, "", sysupdate.Stable); !errors.Is(err, ErrConnect) {
		t.Fatal(err)
	}
	s.Close()
	if _, _, err = c.Latest(t.Context(), "", sysupdate.Stable); !errors.Is(err, ErrConnect) {
		t.Fatal(err)
	}
}

func TestDevelopmentBuilds(t *testing.T) {
	g := &gitea{}
	s := httptest.NewServer(g)
	defer s.Close()
	c := open(t, s, false)
	latest := func(channel, want string) {
		t.Helper()
		o, ok, err := c.Latest(t.Context(), "", channel)
		if err != nil || ok != (want != "") || o.List.Name != want || ok && o.Tag != sysupdate.Tag(want) {
			t.Fatal(channel, want, o, ok, err)
		}
	}
	g.publish(t, "0.9.3-dev.9", 20009, "nine", false, true)
	latest(sysupdate.Stable, "")
	latest(sysupdate.Dev, "0.9.3-dev.9")
	g.publish(t, "0.9.2", 20000, "stable", false, false)
	g.publish(t, "0.9.3-dev.10", 20010, "ten", false, true)
	g.publish(t, "0.9.3-dev.11", 20011, "a draft", true, true)
	latest(sysupdate.Stable, "0.9.2")
	latest(sysupdate.Dev, "0.9.3-dev.10")
	// A build that is no preview, or under a stable tag, counts nowhere.
	g.publish(t, "0.9.3-dev.12", 20012, "x", false, false)
	g.releases = append(g.releases, map[string]any{"tag_name": "v0.9.3-dev.13", "prerelease": true}, map[string]any{"tag_name": "v0.9.3-dev.13"}, map[string]any{"tag_name": "appliance-0.9.9"}, map[string]any{"tag_name": "dev-99-abc", "prerelease": true})
	latest(sysupdate.Stable, "0.9.2")
	latest(sysupdate.Dev, "0.9.3-dev.10")
	// Only its small package is there yet: it counts for the matching system.
	small := sysupdate.PartListName("0.9.3-dev.14", "0.9.3-dev.10")
	list, err := sysupdate.Split(strings.NewReader("x"), sysupdate.Release{Name: "0.9.3-dev.14", Version: 20014, Base: &sysupdate.Base{Name: "0.9.3-dev.10"}}, 3, func(string) (io.WriteCloser, error) { return nopCloser{io.Discard}, nil })
	if err != nil {
		t.Fatal(err)
	}
	data, _ := list.Encode()
	g.files["appliance-0.9.3-dev.14/"+small] = string(data)
	g.releases = append(g.releases, map[string]any{"tag_name": "appliance-0.9.3-dev.14", "prerelease": true, "assets": []map[string]any{{"name": small}}})
	latest(sysupdate.Dev, "0.9.3-dev.10")
	if o, ok, err := c.Latest(t.Context(), "0.9.3-dev.10", sysupdate.Dev); err != nil || !ok || o.List.Name != "0.9.3-dev.14" {
		t.Fatal(o, ok, err)
	}
	if name, err := c.Newest(t.Context()); err != nil || name != "0.9.3-dev.14" {
		t.Fatal(name, err)
	}
	g.publish(t, "0.9.3", 30000, "next", false, false)
	latest(sysupdate.Stable, "0.9.3")
	latest(sysupdate.Dev, "0.9.3")
	var all bytes.Buffer
	o, _, _ := c.Latest(t.Context(), "", sysupdate.Dev)
	if err := c.Fetch(t.Context(), o, 0, &all); err != nil || all.String() != "nex" {
		t.Fatal(all.String(), err)
	}
}
