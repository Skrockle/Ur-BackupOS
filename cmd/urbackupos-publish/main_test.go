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
