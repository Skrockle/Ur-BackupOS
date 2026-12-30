package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/storageprov"
	"ur-backupos/internal/testsupport"
)

// The chosen group width and EC level reach the helper, bound by the digest.
func TestPoolCreateHandsOverTheChosenShape(t *testing.T) {
	for _, c := range []struct {
		disks         int
		width, parity string
		layout        storageprov.Layout
		reserve       int
	}{
		{3, "", "1", storageprov.Layout{Width: 3, Parity: 1, Groups: 1}, 0},
		{4, "", "2", storageprov.Layout{Width: 4, Parity: 2, Groups: 1}, 0},
		{8, "", "3", storageprov.Layout{Width: 8, Parity: 3, Groups: 1}, 0},
		{17, "", "4", storageprov.Layout{Width: 16, Parity: 4, Groups: 1}, 1},
		{24, "8", "2", storageprov.Layout{Width: 8, Parity: 2, Groups: 3}, 0},
		{120, "", "4", storageprov.Layout{Width: 15, Parity: 4, Groups: 8}, 0},
	} {
		f, admin, h := poolRunFixture(t)
		disks, serials := layoutDisks(c.disks, 16e12)
		f.server.browser.diskObserver = fakeLsblk{lsblkJSON(t, disks...)}
		form := url.Values{"csrf": {admin.csrf}, "serial": serials, "width": {c.width}, "parity": {c.parity}}
		_, body := catalogBrowserCall(t, f, admin, "POST", "/admin/storage/pool/plan", form)
		if !strings.Contains(body, `name="width" value="`+c.width+`"`) || !strings.Contains(body, `name="parity" value="`+c.parity+`"`) || strings.Count(body, `type="hidden" name="serial"`) != c.disks {
			t.Fatal(c.disks, "plan does not carry the choice")
		}
		shape := storageprov.Shape{Layout: c.layout, Reserve: serials[c.disks-c.reserve:]}
		plan, err := storageprov.PlanPool(observed(t, f), poolTargets(serials[:c.disks-c.reserve]), shape)
		if err != nil {
			t.Fatal(err)
		}
		create := func(change url.Values) int {
			post := url.Values{"csrf": {admin.csrf}, "serial": serials, "width": {c.width}, "parity": {c.parity}, "confirm": {poolCreatePhrase}, "digest": {plan.Digest}}
			for k, v := range change {
				post[k] = v
			}
			code, _ := catalogBrowserCall(t, f, admin, "POST", "/admin/storage/pool/create", post)
			return code
		}
		if c.parity != "1" && create(url.Values{"parity": {"1"}}) != 409 {
			t.Fatal(c.disks, "another EC level accepted with the digest of the plan")
		}
		if c.width != "" && create(url.Values{"width": {"12"}}) != 409 {
			t.Fatal(c.disks, "another group width accepted with the digest of the plan")
		}
		if code := create(nil); code != 303 {
			t.Fatal(c.disks, "create", code)
		}
		raw, err := os.ReadFile(filepath.Join(h.dir, "request.json"))
		var got struct {
			Targets []storageprov.Target
			storageprov.Shape
		}
		if err != nil || json.Unmarshal(raw, &got) != nil || len(raw) > storageprov.MaxPoolRequest || len(got.Targets) != c.layout.Disks() || got.Layout != c.layout || len(got.Reserve) != c.reserve {
			t.Fatal(c.disks, err, string(raw))
		}
	}
}

// shapedPool is a pool of any shape with its public slot list.
func shapedPool(t *testing.T, f *browserFixture, shape storageprov.Shape, gone ...int) []storageprov.Member {
	t.Helper()
	var disks []map[string]any
	pool := storageprov.Pool{Shape: shape}
	for i, slot := range shape.Layout.SlotNames() {
		serial, uuid := fmt.Sprintf("LAB%05d", i), fmt.Sprintf("11111111-2222-3333-4444-5555%08d", i)
		pool.Slots = append(pool.Slots, storageprov.PoolSlot{Slot: slot, Serial: serial, LUKSUUID: uuid})
		missing := false
		for _, g := range gone {
			missing = missing || g == i
		}
		if !missing {
			disks = append(disks, poolTestDisk(serial, map[string]any{"fstype": "crypto_LUKS", "uuid": uuid, "children": []map[string]any{{"name": "ubos-" + slot, "type": "crypt", "fstype": "xfs", "mountpoints": []string{"/mnt/pool/" + slot}}}}))
		}
	}
	for _, serial := range shape.Reserve {
		disks = append(disks, poolTestDisk(serial, nil))
	}
	list := filepath.Join(testsupport.TempDir(t), "slots.json")
	if err := storageprov.WritePoolList(list, pool); err != nil {
		t.Fatal(err)
	}
	runner := fakeLsblk{lsblkJSON(t, disks...)}
	f.server.browser.diskObserver = runner
	w := newPoolHealthWatch(runner, list, "/mnt/pool")
	w.use = func(slot string) (slotUse, error) {
		return slotUse{used: 100e9, size: 1000e9, device: slot}, nil
	}
	f.server.browser.poolHealth = w
	members, err := storageprov.PoolMembers(observed(t, f), "/mnt/pool")
	if err != nil {
		t.Fatal(err)
	}
	return members
}

func TestPoolPageShowsAndRebuildsAnyShape(t *testing.T) {
	f, admin, h := poolRunFixture(t)
	if err := h.answer(t, "done", "done", 0); err != nil {
		t.Fatal(err)
	}
	page := func() string {
		t.Helper()
		code, body := catalogBrowserCall(t, f, admin, "GET", "/admin/storage/pool", nil)
		if code != 200 {
			t.Fatal(code)
		}
		return body
	}
	three := storageprov.Shape{Layout: storageprov.Layout{Width: 3, Parity: 1, Groups: 1}}
	members := shapedPool(t, f, three)
	if body := page(); !strings.Contains(body, "3 of 3") || !strings.Contains(body, "1.8 TB of 2.0 TB") || !strings.Contains(body, "1 Disk<") || !strings.Contains(body, storageprov.PoolResetDigest(members, three)) || !strings.Contains(body, "The pool is ready") {
		t.Fatal("three disks")
	}
	// Twelve wide with EC:3 in two groups: capacity and failures per group.
	large := storageprov.Shape{Layout: storageprov.Layout{Width: 12, Parity: 3, Groups: 2}, Reserve: []string{"SPARE0001"}}
	members = shapedPool(t, f, large)
	digest := storageprov.PoolResetDigest(members, large)
	body := page()
	for _, want := range []string{"24 of 24", "16.2 TB of 18.0 TB", "3 Disks per group", "Group 2", "12 of 12 · 8.1 TB free", "SPARE0001", digest} {
		if !strings.Contains(body, want) {
			t.Fatal("lacks", want)
		}
	}
	reset := func(digest string) int {
		code, _ := catalogBrowserCall(t, f, admin, "POST", "/admin/storage/pool/reset", url.Values{"csrf": {admin.csrf}, "confirm": {poolResetPhrase}, "digest": {digest}})
		return code
	}
	if reset(storageprov.ResetDigest(members)) != 409 || reset(digest) != 303 {
		t.Fatal("rebuild is not bound to the shape")
	}
	if err := h.answer(t, "done", "done", 0); err != nil {
		t.Fatal(err)
	}
	// Three missing disks in one group use up its reserve, one more stops all.
	shapedPool(t, f, large, 12, 13, 14)
	if body = page(); !strings.Contains(body, "21 of 24") || !strings.Contains(body, "One group has no reserve left") || strings.Contains(body, "Rebuild pool") {
		t.Fatal("no reserve")
	}
	shapedPool(t, f, large, 1, 12)
	if body = page(); !strings.Contains(body, "2 disks are missing") {
		t.Fatal("reduced")
	}
	shapedPool(t, f, large, 12, 13, 14, 15)
	if body = page(); !strings.Contains(body, "Storage stopped") {
		t.Fatal("stopped")
	}
	// A list that contradicts itself allows no rebuild.
	shapedPool(t, f, large)
	if err := os.WriteFile(f.server.browser.poolHealth.slotList, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if body = page(); strings.Contains(body, "Rebuild pool") {
		t.Fatal("rebuild offered for an unknown shape")
	}
}

func TestStoragePageShowsEveryDiskOfALargePool(t *testing.T) {
	f := liveBrowserFixture(t)
	admin := catalogBrowserLogin(t, f, "admin")
	shapedPool(t, f, storageprov.Shape{Layout: storageprov.Layout{Width: 15, Parity: 4, Groups: 8}})
	code, body := catalogBrowserCall(t, f, admin, "GET", "/admin/storage", nil)
	if code != 200 || strings.Count(body, `<tr id="disk-`) != 120 || !strings.Contains(body, "79.2 TB") {
		t.Fatal(code)
	}
	obs, err := f.server.browser.storage(context.Background())
	if err != nil || time.Since(obs.ObservedAt) > time.Minute || *obs.Capacity.Total != 88*1000e9 {
		t.Fatal(err)
	}
}
