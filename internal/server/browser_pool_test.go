package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"testing"
)

type fakeLsblk struct{ json string }

func (f fakeLsblk) Run(ctx context.Context, stdin []byte, name string, args ...string) ([]byte, error) {
	return []byte(f.json), nil
}

func lsblkJSON(t *testing.T, disks ...map[string]any) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"blockdevices": disks})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func poolTestDisk(serial string, extra map[string]any) map[string]any {
	d := map[string]any{"name": "sd" + serial, "type": "disk", "size": 21458059264, "serial": serial, "ro": false, "rm": false, "mountpoints": []string{}}
	for k, v := range extra {
		d[k] = v
	}
	return d
}

// The pool page only observes and plans: it classifies disks, refuses unsafe
// selections and never offers an execute action.
func TestPoolWizardPlansReadOnlyAndRefusesUnsafeDisks(t *testing.T) {
	f := liveBrowserFixture(t)
	admin := catalogBrowserLogin(t, f, "admin")
	operator := catalogBrowserLogin(t, f, "operator")
	disks := []map[string]any{
		poolTestDisk("SYSTEM0001", map[string]any{"children": []map[string]any{{"name": "sda1", "type": "part", "mountpoints": []string{"/"}}}}),
		poolTestDisk("PARTED0001", map[string]any{"pttype": "gpt", "children": []map[string]any{{"name": "sdp1", "type": "part", "mountpoints": []string{}}}}),
		poolTestDisk("OLDLUKS001", map[string]any{"fstype": "crypto_LUKS", "uuid": "0a1b2c3d-0000-4000-8000-0123456789ab"}),
	}
	for i := 0; i < 8; i++ {
		disks = append(disks, poolTestDisk(fmt.Sprintf("FREE%04d", i), nil))
	}
	f.server.browser.diskObserver = fakeLsblk{lsblkJSON(t, disks...)}

	if code, _ := catalogBrowserCall(t, f, operator, "GET", "/admin/storage/pool", nil); code != 403 {
		t.Fatal("pool page open to a non-administrator", code)
	}
	code, body := catalogBrowserCall(t, f, admin, "GET", "/admin/storage/pool", nil)
	if code != 200 || strings.Count(body, `name="serial"`) != 8 || strings.Contains(body, `value="OLDLUKS001"`) || strings.Contains(body, `value="SYSTEM0001"`) || strings.Contains(body, `value="PARTED0001"`) {
		t.Fatal("candidate list wrong", code)
	}
	if strings.Contains(body, "Execute") || strings.Contains(body, "Ausführen</button>") {
		t.Fatal("page offers execution")
	}
	plan := func(serials ...string) (int, string) {
		return catalogBrowserCall(t, f, admin, "POST", "/admin/storage/pool/plan", url.Values{"csrf": {admin.csrf}, "serial": serials})
	}
	free := []string{}
	for i := 0; i < 8; i++ {
		free = append(free, fmt.Sprintf("FREE%04d", i))
	}
	if code, body = plan(free...); code != 200 || !strings.Contains(body, "s7") || !strings.Contains(body, "128,7 GB") && !strings.Contains(body, "128.7 GB") || !strings.Contains(body, "<code>") {
		t.Fatal("valid plan not shown", code)
	}
	if _, body = plan(free[:7]...); strings.Contains(body, "pool-plan") || !strings.Contains(strings.ToLower(body), "exactly eight") && !strings.Contains(body, "genau acht") {
		t.Fatal("seven disks must not plan")
	}
	if _, body = plan(append(append([]string{}, free[:7]...), "SYSTEM0001")...); strings.Contains(body, "pool-plan") {
		t.Fatal("system disk planned")
	}
	if _, body = plan(append(append([]string{}, free[:7]...), "PARTED0001")...); strings.Contains(body, "pool-plan") {
		t.Fatal("partitioned disk planned")
	}
	if _, body = plan(append(append([]string{}, free[:7]...), free[0])...); strings.Contains(body, "pool-plan") {
		t.Fatal("duplicate serial planned")
	}
	// Nothing is planned on a disk of an old pool; the page leads to its way back.
	if _, body = plan(append(append([]string{}, free[:7]...), "OLDLUKS001")...); strings.Contains(body, "pool-plan") {
		t.Fatal("old encrypted disk planned")
	}
	if !strings.Contains(body, `href="/admin/system/config#config-back"`) || strings.Contains(body, "Überschreiben nur mit") {
		t.Fatal("way back to the old pool not shown")
	}
	if code, _ = catalogBrowserCall(t, f, admin, "POST", "/admin/storage/pool/plan", url.Values{"csrf": {"bad"}, "serial": free}); code != 403 {
		t.Fatal("CSRF bypass", code)
	}
}
