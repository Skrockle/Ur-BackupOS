package server

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func usedPool(w *poolHealthWatch, change func(slot string) (used, size uint64, err error)) *poolHealthWatch {
	w.use = func(slot string) (uint64, uint64, error) {
		if change != nil {
			if used, size, err := change(slot); size != 0 || err != nil {
				return used, size, err
			}
		}
		return 100e9, 400e9, nil
	}
	return w
}

func TestPoolCapacityComesFromTheMountedDisks(t *testing.T) {
	for _, c := range []struct {
		name        string
		watch       *poolHealthWatch
		free, total float64
		ok          bool
	}{
		{"even", usedPool(poolHealthFixture(t, -1), nil), 1800e9, 2400e9, true},
		{"one missing", usedPool(poolHealthFixture(t, -1, 0), nil), 1800e9, 2400e9, true},
		{"fullest and smallest count", usedPool(poolHealthFixture(t, -1), func(s string) (uint64, uint64, error) {
			switch s {
			case "s2":
				return 390e9, 400e9, nil
			case "s5":
				return 100e9, 300e9, nil
			}
			return 0, 0, nil
		}), 60e9, 1800e9, true},
		{"one unreadable", usedPool(poolHealthFixture(t, -1), func(s string) (uint64, uint64, error) {
			if s == "s1" {
				return 0, 0, errors.New("io")
			}
			return 0, 0, nil
		}), 0, 0, false},
		{"stopped", usedPool(poolHealthFixture(t, -1, 0, 1, 2), nil), 0, 0, false},
	} {
		b := &browserUI{poolHealth: c.watch}
		obs, err := b.storage(context.Background())
		free, total, ok := obs.capacity()
		if err != nil || free != c.free || total != c.total || ok != c.ok || len(obs.Devices) != 8 {
			t.Errorf("%s: %v %v %v %v", c.name, free, total, ok, err)
		}
	}
	if _, err := (&browserUI{}).storage(context.Background()); !errors.Is(err, errNoStorage) {
		t.Fatal(err)
	}
}

func TestStoragePageOfTheAppliance(t *testing.T) {
	f := liveBrowserFixture(t)
	ui := f.server.browser
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	spool, err := newPoolHandoff(dir, "/mnt/pool")
	if err != nil {
		t.Fatal(err)
	}
	ui.poolSpool, ui.storageObservationFile = spool, ""
	admin := catalogBrowserLogin(t, f, "admin")
	page := func(path string, want ...string) string {
		t.Helper()
		code, body := catalogBrowserCall(t, f, admin, "GET", path, nil)
		if code != 200 {
			t.Fatal(path, code)
		}
		for _, w := range want {
			if !strings.Contains(body, w) {
				t.Fatalf("%s: %q missing in %s", path, w, body)
			}
		}
		return body
	}
	status := func(state string, at time.Time) {
		data, _ := json.Marshal(poolStatus{State: state, At: at})
		if err := os.WriteFile(filepath.Join(dir, "status.json"), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ui.poolHealth = newPoolHealthWatch(fakeLsblk{lsblkJSON(t)}, filepath.Join(dir, "none"), "/mnt/pool")
	page("/admin/overview", "not set up yet")

	// While the helper builds the pool, missing disks are no failure.
	ui.poolHealth = usedPool(poolHealthFixture(t, -1, 4, 5, 6, 7), nil)
	status("running", time.Now())
	if body := page("/admin/storage", "Pool is being created"); strings.Contains(body, "Storage stopped") {
		t.Fatal("alarm during setup")
	}
	if body := page("/admin/overview", "Pool is being created"); strings.Contains(body, "Storage stopped") {
		t.Fatal("alarm during setup")
	}
	status("running", time.Now().Add(-time.Hour))
	page("/admin/storage", "Storage stopped")

	status("done", time.Now())
	ui.poolHealth = usedPool(poolHealthFixture(t, -1, 3), nil)
	body := page("/admin/storage", "1.8 TB of 2.4 TB free", "Serial number", "LAB0000", "LAB0003", "One disk is missing")
	if strings.Contains(body, "No local storage observation") || strings.Contains(body, "Model") {
		t.Fatal(body)
	}
	page("/admin/overview", "1.8 TB")
}
