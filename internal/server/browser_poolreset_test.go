package server

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ur-backupos/internal/storageprov"
)

func poolMemberDisk(i int) map[string]any {
	d := poolTestDisk(fmt.Sprintf("LAB%04d", i), map[string]any{"fstype": "crypto_LUKS", "uuid": fmt.Sprintf("1111111%d-2222-3333-4444-555555555555", i)})
	d["children"] = []map[string]any{{"name": fmt.Sprintf("ubos-s%d", i), "type": "crypt", "fstype": "xfs", "mountpoints": []string{fmt.Sprintf("/mnt/pool/s%d", i)}}}
	return d
}

func TestPoolResetNeedsPhraseAndCurrentDigestAndOnlyHandsOver(t *testing.T) {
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
	disks := []map[string]any{}
	for i := 0; i < 8; i++ {
		disks = append(disks, poolMemberDisk(i))
	}
	f.server.browser.diskObserver = fakeLsblk{lsblkJSON(t, disks...)}

	code, body := catalogBrowserCall(t, f, admin, "GET", "/admin/storage/pool", nil)
	if code != 200 || !strings.Contains(body, "Rebuild pool") || strings.Count(body, "LAB000") < 8 {
		t.Fatal("reset panel missing", code)
	}
	devices, _ := storageprov.Observe(context.Background(), fakeLsblk{lsblkJSON(t, disks...)})
	members, _ := storageprov.PoolMembers(devices, "/mnt/pool")
	digest := storageprov.ResetDigest(members)
	post := func(confirm, dg string) int {
		c, _ := catalogBrowserCall(t, f, admin, "POST", "/admin/storage/pool/reset", url.Values{"csrf": {admin.csrf}, "confirm": {confirm}, "digest": {dg}})
		return c
	}
	if post("", digest) != 409 || post("pool loeschen", digest) != 409 || post(poolResetPhrase, strings.Repeat("a", 64)) != 409 {
		t.Fatal("reset accepted without phrase or current digest")
	}
	if _, err := os.Stat(filepath.Join(dir, "request.json")); err == nil {
		t.Fatal("request written for a refused reset")
	}
	if c, _ := catalogBrowserCall(t, f, admin, "POST", "/admin/storage/pool/reset", url.Values{"csrf": {"bad"}, "confirm": {poolResetPhrase}, "digest": {digest}}); c != 403 {
		t.Fatal("csrf not enforced", c)
	}
	if post(poolResetPhrase, digest) != 303 {
		t.Fatal("valid reset refused")
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "request.json"))
	if !strings.Contains(string(raw), `"action":"reset"`) || !strings.Contains(string(raw), digest) {
		t.Fatal(string(raw))
	}
	if post(poolResetPhrase, digest) != 409 {
		t.Fatal("second reset while the first is unanswered")
	}
	if err := h.answer(t, "done", "done", 0); err != nil {
		t.Fatal(err)
	}
	// A pool that lost a member offers no reset at all.
	f.server.browser.diskObserver = fakeLsblk{lsblkJSON(t, disks[:7]...)}
	if _, body = catalogBrowserCall(t, f, admin, "GET", "/admin/storage/pool", nil); strings.Contains(body, "Rebuild pool") {
		t.Fatal("reset offered for an incomplete pool")
	}
}
