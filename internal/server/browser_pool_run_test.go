package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/storageprov"
)

// answer writes a status as the helper does.
func (h *poolHandoff) answer(t *testing.T, state, step string, disk int) error {
	t.Helper()
	now := time.Now().UTC()
	st := map[string]any{"state": state, "step": step, "at": now, "digest": "d", "bundle_required": false, "action": "create", "started": now.Add(-3 * time.Minute)}
	if disk > 0 {
		st["disk"], st["disks"] = disk, storageprov.PoolSlots
	}
	data, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(h.dir, "status.json"), data, 0o600)
}

func poolRunFixture(t *testing.T) (*browserFixture, catalogBrowserSession, *poolHandoff) {
	t.Helper()
	f := liveBrowserFixture(t)
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	h, err := newPoolHandoff(dir, "/mnt/pool")
	if err != nil {
		t.Fatal(err)
	}
	f.server.browser.poolSpool = h
	return f, catalogBrowserLogin(t, f, "admin"), h
}

func TestPoolPageShowsTheWorkThenTheResultThenThePool(t *testing.T) {
	f, admin, h := poolRunFixture(t)
	members := []map[string]any{}
	for i := range storageprov.PoolSlots {
		members = append(members, poolMemberDisk(i))
	}
	f.server.browser.diskObserver = fakeLsblk{lsblkJSON(t, members...)}
	page := func(path string) string {
		t.Helper()
		code, body := catalogBrowserCall(t, f, admin, "GET", path, nil)
		if code != 200 {
			t.Fatal(path, code)
		}
		return body
	}
	for _, path := range []string{"/admin/storage/pool", "/admin/live?view=pool"} {
		if err := h.answer(t, "running", storageprov.StepDisks, 3); err != nil {
			t.Fatal(err)
		}
		body := page(path)
		for _, want := range []string{"data-live-busy", `aria-current="step"`, `value="3"`, "Encrypt and format the disks", "3 min"} {
			if !strings.Contains(body, want) {
				t.Fatal(path, "lacks", want)
			}
		}
		if strings.Contains(body, "<form action=\"/admin/storage") {
			t.Fatal(path, "offers another request during the work")
		}
		if err := h.answer(t, "done", "done", 0); err != nil {
			t.Fatal(err)
		}
		body = page(path)
		if !strings.Contains(body, "The pool is ready") || strings.Contains(body, "data-live-busy") || strings.Contains(body, `name="serial"`) || strings.Count(body, "LAB000") != storageprov.PoolSlots {
			t.Fatal(path, "does not show the finished pool")
		}
		if strings.Index(body, `id="pool-disks"`) > strings.Index(body, `action="/admin/storage/pool/reset"`) || !strings.Contains(body, "<details") {
			t.Fatal(path, "rebuild not at the end")
		}
		if err := h.answer(t, "failed", storageprov.StepService, 0); err != nil {
			t.Fatal(err)
		}
		if body = page(path); !strings.Contains(body, "the storage did not start") || strings.Contains(body, "The pool is ready") {
			t.Fatal(path, "hides the failure")
		}
	}
}

func TestPoolRequestWithoutAnswerAndInterruptedWorkFail(t *testing.T) {
	_, _, h := poolRunFixture(t)
	if _, ok := h.look(time.Now()); ok {
		t.Fatal("status without a request")
	}
	if err := h.writeRequest("d"); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if st, ok := h.look(now); !ok || st.State != "running" || st.Action != "reset" {
		t.Fatal("request not shown as running", st)
	}
	if st, _ := h.look(now.Add(poolAnswer + time.Second)); st.State != "failed" || st.Step != "silent" {
		t.Fatal("silent helper", st)
	}
	if err := h.answer(t, "running", storageprov.StepDisks, 1); err != nil {
		t.Fatal(err)
	}
	if st, _ := h.look(now); st.State != "running" || st.Disk != 1 {
		t.Fatal("answer ignored", st)
	}
	if st, _ := h.look(now.Add(poolSetupLimit + time.Minute)); st.State != "failed" || st.Step != "interrupted" {
		t.Fatal("interrupted work", st)
	}
	// A status from before this version names neither action nor start.
	if err := os.WriteFile(filepath.Join(h.dir, "status.json"), []byte(`{"state":"done","step":"done","at":"`+now.Add(time.Minute).Format(time.RFC3339)+`","digest":"d","bundle_required":false}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if st, ok := h.look(now); !ok || st.State != "done" {
		t.Fatal("old status refused", st)
	}
}

func TestLiveViewHasTheRightsOfThePageAndNeedsASession(t *testing.T) {
	f, admin, _ := poolRunFixture(t)
	f.server.browser.diskObserver = fakeLsblk{lsblkJSON(t)}
	operator := catalogBrowserLogin(t, f, "operator")
	if code, _ := catalogBrowserCall(t, f, operator, "GET", "/admin/live?view=pool", nil); code != 403 {
		t.Fatal("operator sees the pool through the live view", code)
	}
	for _, q := range []string{"", "?view=", "?view=system", "?view=pool&view=pool", "?view=pool&x=1", "?view=%2Fadmin%2Fusers"} {
		if code, _ := catalogBrowserCall(t, f, admin, "GET", "/admin/live"+q, nil); code != 404 {
			t.Fatal(q, code)
		}
	}
	if code, _ := catalogBrowserCall(t, f, admin, "POST", "/admin/live?view=pool", url.Values{"csrf": {admin.csrf}}); code == 200 || code == 303 {
		t.Fatal("live view takes a form", code)
	}
	if code, _ := catalogBrowserCall(t, f, catalogBrowserSession{client: admin.client}, "GET", "/admin/live?view=pool", nil); code != http.StatusUnauthorized {
		t.Fatal("live view without session", code)
	}
}

func TestPoolRunIsHandedOverOnceAndRedirects(t *testing.T) {
	f, admin, h := poolRunFixture(t)
	disks, serials := []map[string]any{}, []string{}
	for i := range storageprov.PoolSlots {
		serials = append(serials, "FREE000"+string(rune('0'+i)))
		disks = append(disks, poolTestDisk(serials[i], nil))
	}
	f.server.browser.diskObserver = fakeLsblk{lsblkJSON(t, disks...)}
	devices, _ := storageprov.Observe(context.Background(), f.server.browser.diskObserver)
	var targets []storageprov.Target
	for i, s := range serials {
		targets = append(targets, storageprov.Target{Slot: "s" + string(rune('0'+i)), Serial: s})
	}
	plan, err := storageprov.BuildPlan(devices, targets)
	if err != nil {
		t.Fatal(err)
	}
	form := url.Values{"csrf": {admin.csrf}, "serial": serials, "confirm": {poolCreatePhrase}, "digest": {plan.Digest}}
	if code, _ := catalogBrowserCall(t, f, admin, "POST", "/admin/storage/pool/create", form); code != 303 {
		t.Fatal(code)
	}
	if err := os.Remove(filepath.Join(h.dir, "request.json")); err != nil {
		t.Fatal(err)
	}
	if code, _ := catalogBrowserCall(t, f, admin, "POST", "/admin/storage/pool/create", form); code != 409 {
		t.Fatal("second request accepted", code)
	}
	if _, err := os.Stat(filepath.Join(h.dir, "request.json")); err == nil {
		t.Fatal("second request written")
	}
}
