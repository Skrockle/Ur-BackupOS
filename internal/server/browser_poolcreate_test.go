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

	"ur-backupos/internal/storageprov"
)

func TestPoolCreateNeedsPhrasePlanAndEmptyDisksAndOnlyHandsOver(t *testing.T) {
	f := liveBrowserFixture(t)
	admin := catalogBrowserLogin(t, f, "admin")
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	h, err := newPoolHandoff(dir, "/mnt/pool")
	if err != nil {
		t.Fatal(err)
	}
	f.server.browser.poolSpool = h
	disks := []map[string]any{poolTestDisk("OLDLUKS001", map[string]any{"fstype": "crypto_LUKS", "uuid": "0a1b2c3d-0000-4000-8000-0123456789ab"})}
	free := []string{}
	for i := 0; i < 8; i++ {
		free = append(free, fmt.Sprintf("FREE%04d", i))
		disks = append(disks, poolTestDisk(free[i], nil))
	}
	f.server.browser.diskObserver = fakeLsblk{lsblkJSON(t, disks...)}
	devices, _ := storageprov.Observe(context.Background(), fakeLsblk{lsblkJSON(t, disks...)})
	targets := make([]storageprov.Target, 8)
	for i := range targets {
		targets[i] = storageprov.Target{Slot: fmt.Sprintf("s%d", i), Serial: free[i]}
	}
	plan, err := storageprov.BuildPlan(devices, targets)
	if err != nil {
		t.Fatal(err)
	}
	request := filepath.Join(dir, "request.json")

	if _, body := catalogBrowserCall(t, f, admin, "GET", "/admin/storage/pool", nil); strings.Contains(body, "pool-create") {
		t.Fatal("create offered without a plan")
	}
	_, body := catalogBrowserCall(t, f, admin, "POST", "/admin/storage/pool/plan", url.Values{"csrf": {admin.csrf}, "serial": free})
	if !strings.Contains(body, "pool-create") || !strings.Contains(body, plan.Digest) || !strings.Contains(body, poolCreatePhrase) {
		t.Fatal("create not offered for a plan of eight empty disks")
	}
	withOld := append(append([]string{}, free[:7]...), "OLDLUKS001")
	if _, body = catalogBrowserCall(t, f, admin, "POST", "/admin/storage/pool/plan", url.Values{"csrf": {admin.csrf}, "serial": withOld}); strings.Contains(body, `action="/admin/storage/pool/create"`) {
		t.Fatal("create offered although a disk holds old LUKS data")
	}

	post := func(serials []string, confirm, digest, csrf string) int {
		c, _ := catalogBrowserCall(t, f, admin, "POST", "/admin/storage/pool/create", url.Values{"csrf": {csrf}, "serial": serials, "confirm": {confirm}, "digest": {digest}})
		return c
	}
	swapped := append([]string{free[1], free[0]}, free[2:]...)
	for name, code := range map[string]int{
		"no phrase":       post(free, "", plan.Digest, admin.csrf),
		"reset phrase":    post(free, poolResetPhrase, plan.Digest, admin.csrf),
		"stale digest":    post(free, poolCreatePhrase, strings.Repeat("a", 64), admin.csrf),
		"other order":     post(swapped, poolCreatePhrase, plan.Digest, admin.csrf),
		"seven disks":     post(free[:7], poolCreatePhrase, plan.Digest, admin.csrf),
		"old LUKS member": post(withOld, poolCreatePhrase, plan.Digest, admin.csrf),
	} {
		if code != 409 {
			t.Fatal(name, "accepted", code)
		}
	}
	if post(free, poolCreatePhrase, plan.Digest, "bad") != 403 {
		t.Fatal("csrf not enforced")
	}
	if _, err := os.Stat(request); err == nil {
		t.Fatal("request written for a refused create")
	}
	if post(free, poolCreatePhrase, plan.Digest, admin.csrf) != 303 {
		t.Fatal("valid create refused")
	}
	raw, err := os.ReadFile(request)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Action, Digest, Confirm string
		Targets                 []storageprov.Target
	}
	if json.Unmarshal(raw, &got) != nil || got.Action != "create" || got.Digest != plan.Digest || got.Confirm != poolCreatePhrase || len(got.Targets) != 8 || got.Targets[7] != targets[7] {
		t.Fatal(string(raw))
	}

	// While the helper runs, no second request; an existing pool offers no create.
	if err := os.WriteFile(filepath.Join(dir, "status.json"), []byte(`{"state":"running","step":"start","at":"2026-12-20T10:00:00Z","digest":"`+plan.Digest+`","bundle_required":false,"error":""}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if post(free, poolCreatePhrase, plan.Digest, admin.csrf) != 409 {
		t.Fatal("second create while running")
	}
	members := []map[string]any{}
	for i := 0; i < 8; i++ {
		members = append(members, poolMemberDisk(i))
	}
	f.server.browser.diskObserver = fakeLsblk{lsblkJSON(t, append(members, disks...)...)}
	if err := h.answer(t, "done", "done", 0); err != nil {
		t.Fatal(err)
	}
	if _, body = catalogBrowserCall(t, f, admin, "POST", "/admin/storage/pool/plan", url.Values{"csrf": {admin.csrf}, "serial": free}); strings.Contains(body, "pool-create") {
		t.Fatal("create offered although a pool exists")
	}
}
