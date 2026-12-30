package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"ur-backupos/internal/sysupdate"
	"ur-backupos/internal/testsupport"
)

// page is a release page that can lose or change what it receives.
type page struct {
	sync.Mutex
	url       string
	releases  []release
	files     map[int64][]byte
	assets    []asset
	tag       string
	published bool
	damage    int // so many uploads arrive changed
	lose      bool
	removed   []string
}

func (g *page) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.Lock()
	defer g.Unlock()
	if r.Header.Get("Authorization") != "token secret" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	answer := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	path := strings.TrimPrefix(r.URL.Path, "/api/repos/o/r")
	switch {
	case r.Method == "GET" && path == "/releases":
		if r.URL.Query().Get("page") != "1" {
			answer([]release{})
			return
		}
		answer(g.releases)
	case r.Method == "GET" && strings.HasPrefix(path, "/tags/"):
		if g.tag == "" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		answer(map[string]any{"commit": map[string]string{"sha": g.tag}})
	case r.Method == "POST" && path == "/releases":
		var in struct {
			release
			Target string `json:"target_commitish"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		in.ID = 5
		g.releases = append(g.releases, in.release)
		if g.tag == "" {
			g.tag = in.Target
		}
		answer(in.release)
	case r.Method == "POST":
		f, h, err := r.FormFile("attachment")
		if err != nil || r.ContentLength < 1 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		data, _ := io.ReadAll(f)
		if g.damage > 0 {
			g.damage--
			data = append(data, 'x')
		}
		a := asset{ID: int64(len(g.files) + 1), Name: h.Filename, URL: fmt.Sprintf("%s/attachments/%d", g.url, len(g.files)+1)}
		g.files[a.ID] = data
		if !g.lose {
			g.assets = append(g.assets, a)
		}
		answer(a)
	case r.Method == "GET" && strings.HasSuffix(path, "/assets"):
		answer(g.assets)
	case r.Method == "DELETE" && strings.HasPrefix(path, "/tags/"):
		g.removed = append(g.removed, strings.TrimPrefix(path, "/tags/"))
	case r.Method == "DELETE" && !strings.Contains(path, "/assets/"):
		g.removed = append(g.removed, strings.TrimPrefix(path, "/releases/"))
	case r.Method == "DELETE":
		for i, a := range g.assets {
			if strings.HasSuffix(path, fmt.Sprintf("/assets/%d", a.ID)) {
				g.assets = append(g.assets[:i], g.assets[i+1:]...)
				return
			}
		}
		w.WriteHeader(http.StatusNotFound)
	case r.Method == "GET" && strings.HasPrefix(path, "/attachments/"):
		var id int64
		_, _ = fmt.Sscanf(path, "/attachments/%d", &id)
		_, _ = w.Write(g.files[id])
	case r.Method == "PATCH":
		g.published = true
		answer(release{ID: 5})
	default:
		w.WriteHeader(http.StatusTeapot)
	}
}

func TestPublishesOnlyWhatArrivedUnchanged(t *testing.T) {
	retryPause = 0
	dir, commit := testsupport.TempDir(t), strings.Repeat("ab", 20)
	list, err := sysupdate.Split(strings.NewReader("abcdefg"), sysupdate.Release{Version: 1, Name: "0.9.0"}, 3, func(name string) (io.WriteCloser, error) {
		return os.Create(filepath.Join(dir, name))
	})
	if err != nil {
		t.Fatal(err)
	}
	data, err := list.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, sysupdate.PartListName("0.9.0", "")), data, 0o600); err != nil {
		t.Fatal(err)
	}
	small, err := sysupdate.Split(strings.NewReader("ab"), sysupdate.Release{Version: 1, Name: "0.9.0", Base: &sysupdate.Base{Name: "0.8.0"}}, 3, func(name string) (io.WriteCloser, error) {
		return os.Create(filepath.Join(dir, name))
	})
	if err != nil {
		t.Fatal(err)
	}
	if data, err = small.Encode(); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, sysupdate.PartListName("0.9.0", "0.8.0")), data, 0o600); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		page      *page
		token     string
		published bool
		files     int
	}{
		"all arrive":             {&page{}, "secret", true, 6},
		"started by the tag":     {&page{tag: commit}, "secret", true, 6},
		"two damaged on the way": {&page{damage: 2}, "secret", true, 6},
		"always damaged":         {&page{damage: 99}, "secret", false, 1},
		"files vanish":           {&page{lose: true}, "secret", false, 0},
		"tag of another commit":  {&page{tag: strings.Repeat("cd", 20)}, "secret", false, 0},
		"already published":      {&page{releases: []release{{ID: 1, Tag: "v0.9.0"}}}, "secret", false, 0},
		"draft left over":        {&page{releases: []release{{ID: 1, Tag: "v0.9.0", Draft: true}}}, "secret", false, 0},
		"wrong token":            {&page{}, "other", false, 0},
	} {
		t.Run(name, func(t *testing.T) {
			g := c.page
			g.files = map[int64][]byte{}
			s := httptest.NewServer(g)
			defer s.Close()
			g.url = s.URL
			err := run(t.Context(), []string{"--api", s.URL + "/api", "--repo", "o/r", "--commit", commit, "--name", "0.9.0", "--parts", dir}, c.token, io.Discard)
			if (err == nil) != c.published || g.published != c.published || len(g.assets) != c.files {
				t.Fatal(err, g.published, g.assets)
			}
			if err != nil && strings.Contains(err.Error(), "secret") {
				t.Fatal("token in the message")
			}
		})
	}
	if run(t.Context(), []string{"--api", "http://192.0.2.1/api", "--repo", "o/r", "--commit", commit, "--name", "0.9.0"}, "secret", io.Discard) == nil {
		t.Fatal("token over an open connection")
	}
}

func TestDevelopmentBuilds(t *testing.T) {
	retryPause = 0
	dir, commit := testsupport.TempDir(t), strings.Repeat("ab", 20)
	const name = "0.9.3-dev.4"
	list, err := sysupdate.Split(strings.NewReader("abcdefg"), sysupdate.Release{Version: 20004, Name: name}, 3, func(name string) (io.WriteCloser, error) {
		return os.Create(filepath.Join(dir, name))
	})
	if err != nil {
		t.Fatal(err)
	}
	data, _ := list.Encode()
	if err = os.WriteFile(filepath.Join(dir, sysupdate.PartListName(name, "")), data, 0o600); err != nil {
		t.Fatal(err)
	}
	g := &page{files: map[int64][]byte{}}
	s := httptest.NewServer(g)
	defer s.Close()
	g.url = s.URL
	call := func(args ...string) error {
		return run(t.Context(), append([]string{"--api", s.URL + "/api", "--repo", "o/r"}, args...), "secret", io.Discard)
	}
	if err = call("--commit", commit, "--name", name, "--parts", dir); err != nil {
		t.Fatal(err)
	}
	if r := g.releases[0]; r.Tag != "appliance-0.9.3-dev.4" || !r.Prerelease || !r.Draft {
		t.Fatal(r)
	}
	// The rest of a failed run is replaced, the published build only added to.
	g.assets = nil
	if err = call("--commit", commit, "--name", name, "--parts", dir); err != nil || strings.Join(g.removed, " ") != "5" {
		t.Fatal(err, g.removed)
	}
	g.removed, g.releases = nil, []release{{ID: 5, Tag: "appliance-" + name, Prerelease: true}}
	if call("--commit", commit, "--name", name, "--parts", dir) == nil || call("--commit", strings.Repeat("cd", 20), "--name", name, "--parts", dir, "--add") == nil {
		t.Fatal("published twice, or for another commit")
	}
	g.assets = nil
	if err = call("--commit", commit, "--name", name, "--parts", dir, "--add"); err != nil || len(g.assets) != 4 || !strings.HasSuffix(g.assets[3].Name, ".parts.json") {
		t.Fatal(err, g.assets)
	}
	var number strings.Builder
	next := func(version string) error {
		number.Reset()
		return run(t.Context(), []string{"--api", s.URL + "/api", "--repo", "o/r", "--next-build", version}, "secret", &number)
	}
	if err = next("0.9.3"); err != nil || number.String() != "5\n" {
		t.Fatal(number.String(), err)
	}
	if err = next("0.9.4"); err != nil || number.String() != "1\n" {
		t.Fatal(number.String(), err)
	}
	g.releases = append(g.releases, release{ID: 6, Tag: "v0.9.3"})
	if next("0.9.3") == nil || next("0.9.3-dev.1") == nil {
		t.Fatal("build of a published version")
	}
	g.releases = []release{
		{ID: 1, Tag: "appliance-0.9.3-dev.9", Prerelease: true}, {ID: 2, Tag: "appliance-0.9.3-dev.10", Prerelease: true},
		{ID: 3, Tag: "appliance-0.9.3-dev.2", Prerelease: true}, {ID: 4, Tag: "appliance-0.9.2-dev.99", Prerelease: true},
		{ID: 5, Tag: "v0.9.2"}, {ID: 6, Tag: "dev-523-f9facab0cee4", Prerelease: true}, {ID: 7, Tag: "build-inputs-1", Prerelease: true},
		{ID: 8, Tag: "image-0.9.0", Prerelease: true}, {ID: 9, Tag: "appliance-0.9.1-dev.1"}, {ID: 10, Tag: "v0.9.1-dev.1", Prerelease: true},
	}
	if call("--prune-dev", "0") == nil || call("--prune-dev", "-1") == nil || call("--prune-dev", "2", "--name", name) == nil || len(g.removed) != 0 {
		t.Fatal("accepted", g.removed)
	}
	if err = call("--prune-dev", "2"); err != nil || strings.Join(g.removed, " ") != "3 appliance-0.9.3-dev.2 4 appliance-0.9.2-dev.99" {
		t.Fatal(err, g.removed)
	}
}
