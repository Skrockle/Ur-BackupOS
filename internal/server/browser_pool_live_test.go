package server

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"ur-backupos/internal/storageprov"
)

// changingLsblk answers with the pool members once the synthetic helper is done.
type changingLsblk struct {
	mu  sync.Mutex
	now fakeLsblk
}

func (c *changingLsblk) Run(ctx context.Context, in []byte, name string, args ...string) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now.Run(ctx, in, name, args...)
}

// Development-only fixture of tools/browser-pool-check.cjs: a synthetic helper
// answers the request of the page step by step. No disk is touched.
func TestBrowserPoolLiveFixture(t *testing.T) {
	manifest := os.Getenv("URBACKUPOS_BROWSER_POOL_FIXTURE")
	if manifest == "" {
		t.Skip("explicit browser fixture not selected")
	}
	if !filepath.IsAbs(manifest) {
		t.Fatal("absolute manifest path required")
	}
	f, _, h := poolRunFixture(t)
	free, members := []map[string]any{}, []map[string]any{}
	for i := range storageprov.PoolSlots {
		free = append(free, poolTestDisk(fmt.Sprintf("FREE%04d", i), nil))
		members = append(members, poolMemberDisk(i))
	}
	disks := &changingLsblk{now: fakeLsblk{lsblkJSON(t, free...)}}
	f.server.browser.diskObserver = disks
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	t.Cleanup(func() { stop(); <-done })
	go func() {
		defer close(done)
		wait := func(d time.Duration) bool {
			select {
			case <-ctx.Done():
				return false
			case <-time.After(d):
				return true
			}
		}
		request := filepath.Join(h.dir, "request.json")
		for {
			if _, err := os.Stat(request); err == nil {
				break
			}
			if !wait(100 * time.Millisecond) {
				return
			}
		}
		if !wait(3 * time.Second) {
			return
		}
		for _, s := range []string{storageprov.StepCheck, storageprov.StepDisks, storageprov.StepBoot, storageprov.StepService, storageprov.StepBundle, storageprov.StepReady} {
			last := 0
			if s == storageprov.StepDisks {
				last = storageprov.PoolSlots
			}
			for n := 0; n <= last; n++ {
				if err := h.answer(t, "running", s, n); err != nil {
					t.Error(err)
					return
				}
				if !wait(2500 * time.Millisecond) {
					return
				}
			}
		}
		disks.mu.Lock()
		disks.now = fakeLsblk{lsblkJSON(t, members...)}
		disks.mu.Unlock()
		if err := h.answer(t, "done", "done", 0); err != nil {
			t.Error(err)
		}
	}()
	writeLiveBrowserFixture(t, f, manifest)
}
