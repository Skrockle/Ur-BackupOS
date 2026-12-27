package configbackup

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func putAll(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func tree(t *testing.T, root string, skip ...string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name, _ := filepath.Rel(root, path)
		for _, s := range skip {
			if name == s {
				return filepath.SkipDir
			}
		}
		if !d.IsDir() {
			data, err := os.ReadFile(path)
			out[name] = string(data)
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

var (
	device = map[string]string{"server/server.json": "new", "server/state/state.db": "new", "system/host.json": "new", "system/network.json": "stays", "keys/other": "new", "config/x": "stays"}
	inFile = map[string]string{"server/server.json": "old", "server/state/state.db": "old", "system/host.json": "old", "system/network.json": "old", "system/firewall.json": "old", "pool/pool.json": "old", "keys/ubos-s0.key": "old", "rustfs/credentials.env": "old", "rustfs-ca.pem": "old", "rescue/recipient.txt": "old"}
)

func replacement(t *testing.T) Replacement {
	t.Helper()
	r := Replacement{Root: t.TempDir()}
	putAll(t, r.Root, device)
	if err := r.Prepare(); err != nil {
		t.Fatal(err)
	}
	putAll(t, r.Incoming(), inFile)
	return r
}

func TestSwapReplacesOnlyWhatBelongsToTheFile(t *testing.T) {
	r := replacement(t)
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	if err := r.Swap(Items(Summary{Pool: true, Moved: true}), now, "admin", "c", now); err != nil {
		t.Fatal(err)
	}
	got := tree(t, r.Root, "restore", "replaced")
	want := maps.Clone(inFile)
	delete(want, "system/firewall.json") // belongs to the earlier address
	want["system/network.json"], want["config/x"] = "stays", "stays"
	if !maps.Equal(got, want) {
		t.Fatal(got)
	}
	if err := r.Swap([]string{"server"}, now.Add(time.Hour), "admin", "c", now); err == nil {
		t.Fatal("second swap while one is open")
	}
	if err := r.Finish(); err != nil {
		t.Fatal(err)
	}
	if err := r.Undo(); err != nil || !maps.Equal(got, tree(t, r.Root, "restore", "replaced")) {
		t.Fatal("finished restore went back", err)
	}
	old := tree(t, filepath.Join(r.Root, "replaced/20261227T120000Z"))
	if old["server/state/state.db"] != "new" || old["keys/other"] != "new" {
		t.Fatal("earlier state not kept", old)
	}
}

func TestInterruptedSwapGoesBackFromEveryStep(t *testing.T) {
	defer func() { rename = os.Rename }()
	stop := errors.New("power cut")
	now := time.Now()
	for steps := 0; ; steps++ {
		r := replacement(t)
		done := 0
		limit := func(n int) func(string, string) error {
			done = 0
			return func(from, to string) error {
				if done == n {
					return stop
				}
				done++
				return os.Rename(from, to)
			}
		}
		rename = limit(steps)
		err := r.Swap(Items(Summary{Pool: true}), now, "admin", "c", now)
		if err != nil && !errors.Is(err, stop) {
			t.Fatal(err)
		}
		complete := err == nil
		// The way back may be interrupted as well.
		for back := range 3 {
			rename = limit(back)
			if err := r.Undo(); err != nil && !errors.Is(err, stop) {
				t.Fatal(steps, back, err)
			}
		}
		rename = os.Rename
		if err := r.Undo(); err != nil {
			t.Fatal(steps, err)
		}
		if got := tree(t, r.Root, "restore", "replaced"); !maps.Equal(got, device) {
			t.Fatal(steps, got)
		}
		if j, err := r.Journal(); err != nil || j != nil {
			t.Fatal("journal left", j, err)
		}
		if complete {
			if steps < 10 {
				t.Fatal("too few steps", steps)
			}
			return
		}
	}
}

func TestDirectoryMadeInTheGapIsKeptAside(t *testing.T) {
	r := replacement(t)
	defer func() { rename = os.Rename }()
	n := 0
	rename = func(from, to string) error {
		if n++; n == 2 {
			return errors.New("power cut")
		}
		return os.Rename(from, to)
	}
	now := time.Now()
	if r.Swap([]string{"server"}, now, "admin", "c", now) == nil {
		t.Fatal("no interruption")
	}
	rename = os.Rename
	putAll(t, r.Root, map[string]string{"server/made": "between"})
	if err := r.Undo(); err != nil {
		t.Fatal(err)
	}
	if got := tree(t, r.Root, "restore", "replaced"); !maps.Equal(got, device) {
		t.Fatal(got)
	}
}

func TestJournalNamesOnlyKnownPlaces(t *testing.T) {
	r := replacement(t)
	if r.Swap([]string{"system/network.json"}, time.Now(), "a", "c", time.Now()) == nil || r.Swap([]string{"../etc"}, time.Now(), "a", "c", time.Now()) == nil {
		t.Fatal("foreign place accepted")
	}
	putAll(t, r.Root, map[string]string{"restore/journal.json": `{"stamp":"20261227T120000Z","phase":"swapping","items":[{"path":"../../etc","had":true}],"actor":"a","content":"c","asked":"2026-12-27T12:00:00Z"}`})
	if err := r.Undo(); err == nil || !strings.Contains(err.Error(), "unreadable") {
		t.Fatal(err)
	}
}
