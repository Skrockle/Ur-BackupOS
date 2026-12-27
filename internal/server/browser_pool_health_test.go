package server

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ur-backupos/internal/storageprov"
	"ur-backupos/internal/testsupport"
)

// poolHealthFixture has eight recorded disks, of which the given ones are gone
// and closed is connected but not open.
func poolHealthFixture(t *testing.T, closed int, gone ...int) *poolHealthWatch {
	t.Helper()
	var disks []map[string]any
	var slots []storageprov.PoolSlot
	for i := range storageprov.PoolSlots {
		d := poolMemberDisk(i)
		slots = append(slots, storageprov.PoolSlot{Slot: fmt.Sprintf("s%d", i), Serial: fmt.Sprintf("LAB%04d", i), LUKSUUID: d["uuid"].(string)})
		if i == closed {
			delete(d, "children")
		}
		keep := true
		for _, g := range gone {
			keep = keep && g != i
		}
		if keep {
			disks = append(disks, d)
		}
	}
	list := filepath.Join(testsupport.TempDir(t), "slots.json")
	if err := storageprov.WriteSlotList(list, slots); err != nil {
		t.Fatal(err)
	}
	return newPoolHealthWatch(fakeLsblk{lsblkJSON(t, disks...)}, list, "/mnt/pool")
}

func TestPoolHealthOnStoragePageAndOverview(t *testing.T) {
	f := liveBrowserFixture(t)
	admin, operator := catalogBrowserLogin(t, f, "admin"), catalogBrowserLogin(t, f, "operator")
	unknown := newPoolHealthWatch(fakeLsblk{lsblkJSON(t)}, filepath.Join(t.TempDir(), "missing.json"), "/mnt/pool")
	for _, c := range []struct {
		name, state, text string
		watch             *poolHealthWatch
		more              []string
		point             bool
	}{
		{"unknown", "", "Disk state unknown", unknown, nil, false},
		{"complete", "done", "All disks in use", poolHealthFixture(t, -1), nil, false},
		{"reduced", "attention", "One disk is missing", poolHealthFixture(t, -1, 3), []string{"Slot s3", "LAB0003, not found"}, true},
		{"closed", "attention", "One disk is missing", poolHealthFixture(t, 4), []string{"Slot s4", "LAB0004, connected but not open"}, true},
		{"no reserve", "failed", "No reserve left, one more failure stops the storage", poolHealthFixture(t, 1, 3), []string{"LAB0001, connected but not open", "LAB0003, not found"}, true},
		{"stopped", "failed", "Storage stopped", poolHealthFixture(t, -1, 0, 1, 2), []string{"5 of 8 disks in use"}, true},
	} {
		f.server.browser.poolHealth = c.watch
		mark := `<span class="point" data-state="` + c.state + `">` + c.text + `</span>`
		_, storage := catalogBrowserCall(t, f, admin, "GET", "/admin/storage", nil)
		code, overview := catalogBrowserCall(t, f, admin, "GET", "/admin/overview", nil)
		if code != 200 || !strings.Contains(storage, mark) {
			t.Fatal(c.name, "state missing on the storage page", code)
		}
		if strings.Contains(overview, mark) != c.point || strings.Contains(overview, `aria-label="View: `+c.text+`"`) != c.point {
			t.Fatal(c.name, "wrong on the overview")
		}
		for _, want := range c.more {
			if !strings.Contains(storage, want) || !strings.Contains(overview, want) {
				t.Fatal(c.name, "missing", want)
			}
		}
		if _, body := catalogBrowserCall(t, f, operator, "GET", "/admin/overview", nil); strings.Contains(body, c.text) {
			t.Fatal(c.name, "shown without storage rights")
		}
	}

	f.server.browser.poolHealth = nil
	if _, body := catalogBrowserCall(t, f, admin, "GET", "/admin/storage", nil); strings.Contains(body, "Disk state unknown") {
		t.Fatal("state shown without disk observation")
	}
}

func TestPoolHealthNamesNoDiskWithoutTheSlotList(t *testing.T) {
	var disks []map[string]any
	for i := range 7 {
		disks = append(disks, poolMemberDisk(i))
	}
	w := newPoolHealthWatch(fakeLsblk{lsblkJSON(t, disks...)}, filepath.Join(t.TempDir(), "missing.json"), "/mnt/pool")
	h := poolHealthView(browserView{Language: "de"}, w.health(context.Background()))
	if h.State != "attention" || len(h.Missing) != 1 || h.Missing[0] != (browserMissingDisk{Slot: "Platz s7"}) {
		t.Fatalf("%+v", h)
	}
}

type hangingLsblk struct {
	started atomic.Int32
	release chan struct{}
}

func (h *hangingLsblk) Run(context.Context, []byte, string, ...string) ([]byte, error) {
	h.started.Add(1)
	<-h.release // ignores its context, like a process stuck on a dead disk
	return nil, errors.New("gave up")
}

func TestPoolHealthSurvivesAHangingDisk(t *testing.T) {
	r := &hangingLsblk{release: make(chan struct{})}
	defer close(r.release)
	w := newPoolHealthWatch(r, "", "/mnt/pool")
	w.wait = 50 * time.Millisecond
	begin := time.Now()
	for range 20 {
		if h := w.health(context.Background()); h.State != storageprov.PoolUnknown {
			t.Fatal(h.State)
		}
	}
	if took := time.Since(begin); took > 5*time.Second {
		t.Fatal("pages waited", took)
	}
	if n := r.started.Load(); n != 1 {
		t.Fatal("observations piled up:", n)
	}
}

func TestPoolHealthReusesAndDropsOldAnswers(t *testing.T) {
	now, calls, hang := time.Unix(1_800_000_000, 0), 0, make(chan struct{})
	defer close(hang)
	w := &poolHealthWatch{wait: time.Second, now: func() time.Time { return now }}
	w.observe = func(context.Context) storageprov.PoolHealth {
		if calls++; calls > 2 {
			<-hang
		}
		return storageprov.PoolHealth{State: storageprov.PoolComplete}
	}
	step := func(d time.Duration, want storageprov.PoolState, wantCalls int) {
		t.Helper()
		now = now.Add(d)
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		if h := w.health(ctx); h.State != want {
			t.Fatal(h.State, want)
		}
		if wantCalls != 0 && calls != wantCalls {
			t.Fatal(calls, wantCalls)
		}
	}
	step(0, storageprov.PoolComplete, 1)
	step(poolHealthReuse/2, storageprov.PoolComplete, 1)
	step(poolHealthReuse, storageprov.PoolComplete, 2)
	step(poolHealthReuse, storageprov.PoolComplete, 0) // third one hangs, the last answer is recent
	step(poolHealthLifetime, storageprov.PoolUnknown, 0)
}

// The console runs without privileges; the real command must work that way.
func TestPoolHealthRunsUnprivileged(t *testing.T) {
	if _, err := storageprov.Observe(context.Background(), lsblkRunner{}); err != nil {
		t.Skip("no usable lsblk here:", err)
	}
	if h := newPoolHealthWatch(lsblkRunner{}, "", "/mnt/ubos-pool").health(context.Background()); h.State != storageprov.PoolUnknown {
		t.Fatal("pool invented", h.State)
	}
}
