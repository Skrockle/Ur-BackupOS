package server

import (
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/testsupport"
)

func TestBrowserStorageReadOnlyAccess(t *testing.T) {
	f := liveBrowserFixture(t)
	admin := catalogBrowserLogin(t, f, "admin")
	const route = "/admin/storage"
	call := func(s catalogBrowserSession, method, path string, form url.Values, want int) string {
		t.Helper()
		status, body := catalogBrowserCall(t, f, s, method, path, form)
		if status != want {
			t.Fatalf("%s %s returned %d, want %d", method, path, status, want)
		}
		return body
	}
	body := call(admin, http.MethodGet, route, nil, 200)
	for _, text := range []string{`aria-current="page"`, `href="/admin/storage"`, "No local storage observation configured", "Capacity", "Devices", "Heal"} {
		if !strings.Contains(body, text) {
			t.Errorf("missing %q", text)
		}
	}
	if strings.Contains(body, `action="/admin/storage`) {
		t.Fatal("storage action exposed")
	}
	call(catalogBrowserSession{client: f.client(t, "admin")}, http.MethodGet, route, nil, 303)
	for _, role := range []string{"operator", "auditor"} {
		nonAdmin := catalogBrowserLogin(t, f, role)
		body := call(nonAdmin, http.MethodGet, route, nil, 403)
		if strings.Contains(body, `href="/admin/storage"`) || strings.Contains(body, "No local storage observation configured") {
			t.Fatal("storage exposed to", role)
		}
	}
	call(admin, http.MethodGet, route+"?path=private", nil, 400)
	call(admin, http.MethodPost, route, url.Values{"csrf": {admin.csrf}}, 405)
	call(admin, http.MethodPut, route, nil, 405)
}

func storageFixtureJSON(observed time.Time, devices string, heal string) string {
	return fmt.Sprintf(`{"version":1,"observed_at":%q,"capacity":{"total_bytes":20000000000,"free_bytes":12000000000},"devices":%s%s}`, observed.UTC().Format(time.RFC3339), devices, heal)
}

func newStorageObservationFixturePath(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(testsupport.TempDir(t), "observations")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, "storage.json")
}

func TestBrowserStorageObservation(t *testing.T) {
	path := newStorageObservationFixturePath(t)
	f := browserFixtureWithConfig(t, false, false, func(c *Config) { c.StorageObservationFile = path })
	admin := catalogBrowserLogin(t, f, "admin")
	call := func(want int, texts ...string) string {
		t.Helper()
		code, body := catalogBrowserCall(t, f, admin, "GET", "/admin/storage", nil)
		if code != want {
			t.Fatalf("status = %d, want %d", code, want)
		}
		for _, text := range texts {
			if !strings.Contains(body, text) {
				t.Errorf("missing %q", text)
			}
		}
		for _, text := range []string{path, "private-marker"} {
			if strings.Contains(body, text) {
				t.Fatal("raw input exposed")
			}
		}
		return body
	}
	write := func(value string) {
		t.Helper()
		tmp := path + ".next"
		if err := os.WriteFile(tmp, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(tmp, path); err != nil {
			t.Fatal(err)
		}
	}
	call(503, "Storage observation unavailable")
	now := time.Now().UTC().Truncate(time.Second)
	allOnline := `[{"slot":2,"state":"online","replacement":true},{"slot":1,"state":"online","replacement":false}]`
	mixed := strings.Replace(allOnline, `"slot":1,"state":"online"`, `"slot":1,"state":"missing"`, 1)
	heal := func(at time.Time, result string) string {
		return fmt.Sprintf(`,"heal":{"checked_at":%q,"result":%q}`, at.Format(time.RFC3339), result)
	}
	data := storageFixtureJSON(now, allOnline, "")
	write(data)
	call(200, "20.0 GB", "12.0 GB", "2 of 2 observed", "Replacement", "Not independently checked", "UTC")
	b, err := os.ReadFile(path)
	if err != nil || string(b) != data {
		t.Fatal("GET altered the observation file", err)
	}
	write(storageFixtureJSON(now, allOnline, heal(now, "incomplete")))
	call(200, "2 of 2 observed", "Independent check found incomplete heal")
	write(storageFixtureJSON(now, allOnline, heal(now, "verified")))
	call(200, "2 of 2 observed", "Independently verified at the time shown")
	write(storageFixtureJSON(now, mixed, ""))
	call(200, "1 of 2 observed", "Missing", "Not independently checked")
	write(storageFixtureJSON(now, allOnline, heal(now.Add(-16*time.Minute), "verified")))
	if body := call(200, "2 of 2 observed", "Heal check is stale"); strings.Contains(body, "Independently verified at the time shown") {
		t.Fatal("stale Heal displayed as verified")
	}
	write(storageFixtureJSON(now.Add(-16*time.Minute), allOnline, ""))
	if body := call(200, "Storage observation is stale", "Not independently checked"); strings.Contains(body, "20.0 GB") || strings.Contains(body, "2 of 2 observed") {
		t.Fatal("stale values displayed")
	}
	for name, malformed := range map[string]string{
		"raw field":                 strings.Replace(data, `"version":1`, `"version":1,"path":"private-marker"`, 1),
		"duplicate field":           strings.Replace(data, `"version":1`, `"version":1,"version":1`, 1),
		"duplicate slot":            strings.Replace(data, `"slot":2`, `"slot":1`, 1),
		"capacity exceeds total":    strings.Replace(data, "12000000000", "22000000000", 1),
		"free absent":               strings.Replace(data, `,"free_bytes":12000000000`, "", 1),
		"replacement absent":        strings.Replace(data, `,"replacement":true`, "", 1),
		"raw device state":          strings.Replace(data, `"online"`, `"private-marker"`, 1),
		"future observation":        storageFixtureJSON(now.Add(time.Hour), allOnline, ""),
		"heal later than inventory": storageFixtureJSON(now, allOnline, heal(now.Add(time.Second), "verified")),
		"backend-reported result":   storageFixtureJSON(now, allOnline, heal(now, "completed")),
		"oversize":                  strings.Repeat(" ", 32<<10) + data,
		"trailing value":            data + `{}`,
	} {
		t.Run(name, func(t *testing.T) {
			write(malformed)
			call(503, "Storage observation unavailable")
		})
	}
	write(data)
	if err := os.Chmod(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	call(503, "Storage observation unavailable")
	if err := os.Chmod(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	call(503, "Storage observation unavailable")
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, path+".original"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path+".original", path); err != nil {
		t.Fatal(err)
	}
	call(503, "Storage observation unavailable")
}

func TestStorageObservationVersionTwoDetailsAreBoundedAndOptional(t *testing.T) {
	path := newStorageObservationFixturePath(t)
	write := func(devices string, version int) error {
		data := fmt.Sprintf(`{"version":%d,"observed_at":%q,"capacity":{"total_bytes":20000000000,"free_bytes":12000000000},"devices":%s}`, version, time.Now().UTC().Format(time.RFC3339), devices)
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		_, err := readStorageObservation(path)
		return err
	}
	good := `[{"slot":1,"state":"online","replacement":false,"size_bytes":1000,"free_bytes":400,"model":"Virtual disk 1.0"}]`
	if err := write(good, 2); err != nil {
		t.Fatal("valid v2 details rejected", err)
	}
	for name, devices := range map[string]string{
		"details in v1":     good,
		"free above size":   `[{"slot":1,"state":"online","replacement":false,"size_bytes":10,"free_bytes":11}]`,
		"free without size": `[{"slot":1,"state":"online","replacement":false,"free_bytes":1}]`,
		"zero size":         `[{"slot":1,"state":"online","replacement":false,"size_bytes":0}]`,
		"markup in model":   `[{"slot":1,"state":"online","replacement":false,"model":"<b>x</b>"}]`,
		"long model":        `[{"slot":1,"state":"online","replacement":false,"model":"` + strings.Repeat("a", 65) + `"}]`,
	} {
		version := 2
		if name == "details in v1" {
			version = 1
		}
		if write(devices, version) == nil {
			t.Fatal("accepted", name)
		}
	}
}

func TestSizesAreHumanReadableUpToPetabytes(t *testing.T) {
	de, en := browserView{Language: "de"}, browserView{Language: "en"}
	for _, tc := range []struct {
		in       float64
		de, want string
	}{
		{999, "999 B", "999 B"},
		{1500, "1,5 KB", "1.5 KB"},
		{21458059264, "21,5 GB", "21.5 GB"},
		{171127603200, "171,1 GB", "171.1 GB"},
		{74e12, "74,0 TB", "74.0 TB"},
		{3.2e15, "3,2 PB", "3.2 PB"},
	} {
		if got := de.size(tc.in); got != tc.de {
			t.Fatalf("de %v: %q", tc.in, got)
		}
		if got := en.size(tc.in); got != tc.want {
			t.Fatalf("en %v: %q", tc.in, got)
		}
	}
}

func TestStoragePoolBlockIsVersionThreeBoundedAndHonest(t *testing.T) {
	path := newStorageObservationFixturePath(t)
	devices := func(n int) string {
		parts := []string{}
		for i := 1; i <= n; i++ {
			parts = append(parts, fmt.Sprintf(`{"slot":%d,"state":"online","replacement":false,"size_bytes":1000,"free_bytes":%d}`, i, 900-i))
		}
		return "[" + strings.Join(parts, ",") + "]"
	}
	write := func(version int, pool string) error {
		data := fmt.Sprintf(`{"version":%d,"observed_at":%q,"devices":%s,"pool":%s}`, version, time.Now().UTC().Format(time.RFC3339), devices(8), pool)
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		_, err := readStorageObservation(path)
		return err
	}
	good := `{"engine":"RustFS","version":"1.0.7","ready":true,"read_quorum":true,"write_quorum":true,"missing_drives":0,"unavailable_drives":0,"sets":[{"slots":[1,2,3,4,5,6,7,8]}]}`
	if err := write(3, good); err != nil {
		t.Fatal("valid pool rejected", err)
	}
	for name, pool := range map[string]string{
		"unknown slot":   `{"sets":[{"slots":[1,2,3,4,5,6,7,9]}]}`,
		"slot in two":    `{"sets":[{"slots":[1,2,3,4]},{"slots":[4,5,6,7]}]}`,
		"parity too big": `{"sets":[{"slots":[1,2,3,4],"parity":3}]}`,
		"markup engine":  `{"engine":"<b>x</b>","sets":[]}`,
		"one disk set":   `{"sets":[{"slots":[1]}]}`,
		"negative count": `{"missing_drives":-1,"sets":[]}`,
		"absurd usage":   `{"usable_bytes":10,"used_raw_bytes":100,"sets":[]}`,
	} {
		if write(3, pool) == nil {
			t.Fatal("accepted", name)
		}
	}
	if write(2, good) == nil {
		t.Fatal("pool block accepted in version 2")
	}

	// Rendering: parity is unconfirmed, so no usable capacity is invented.
	f := browserFixtureWithConfig(t, false, false, func(c *Config) { c.StorageObservationFile = path })
	admin := catalogBrowserLogin(t, f, "admin")
	if err := write(3, good); err != nil {
		t.Fatal(err)
	}
	_, body := catalogBrowserCall(t, f, admin, "GET", "/admin/storage", nil)
	if !strings.Contains(body, "Storage pool") || !strings.Contains(body, "RustFS 1.0.7") || !strings.Contains(body, "Not confirmed") || !strings.Contains(body, "<meter") {
		t.Fatal("pool panel missing")
	}
	confirmed := strings.Replace(good, `"slots":[1,2,3,4,5,6,7,8]`, `"slots":[1,2,3,4,5,6,7,8],"parity":2`, 1)
	if err := write(3, confirmed); err != nil {
		t.Fatal(err)
	}
	if _, body = catalogBrowserCall(t, f, admin, "GET", "/admin/storage", nil); strings.Contains(body, "Not confirmed") || !strings.Contains(body, "6.0 KB") {
		t.Fatal("confirmed parity must show 6/8 usable of the smallest disk")
	}
	withUsage := strings.Replace(confirmed, `"sets":`, `"buckets":1,"objects":63,"data_bytes":881000000,"usable_bytes":128345702400,"used_raw_bytes":3500000000,"sets":`, 1)
	if err := write(3, withUsage); err != nil {
		t.Fatal("engine usage rejected", err)
	}
	if _, body = catalogBrowserCall(t, f, admin, "GET", "/admin/storage", nil); !strings.Contains(body, "Usable capacity") || !strings.Contains(body, "63") || !strings.Contains(body, "128.3 GB") {
		t.Fatal("engine reported usage missing")
	}
}

func TestStorageDeviceThroughputIsBoundedAndShown(t *testing.T) {
	path := newStorageObservationFixturePath(t)
	write := func(version int, dev string) error {
		data := fmt.Sprintf(`{"version":%d,"observed_at":%q,"devices":[%s]}`, version, time.Now().UTC().Format(time.RFC3339), dev)
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		_, err := readStorageObservation(path)
		return err
	}
	ok := `{"slot":1,"state":"online","replacement":false,"size_bytes":1000,"free_bytes":500,"read_bps":2500000,"write_bps":0}`
	if err := write(2, ok); err != nil {
		t.Fatal("valid throughput rejected", err)
	}
	if write(1, ok) == nil {
		t.Fatal("throughput accepted in version 1")
	}
	if write(2, strings.Replace(ok, "2500000", "99999999999999", 1)) == nil {
		t.Fatal("absurd throughput accepted")
	}
	f := browserFixtureWithConfig(t, false, false, func(c *Config) { c.StorageObservationFile = path })
	admin := catalogBrowserLogin(t, f, "admin")
	if err := write(2, ok); err != nil {
		t.Fatal(err)
	}
	if _, body := catalogBrowserCall(t, f, admin, "GET", "/admin/storage", nil); !strings.Contains(body, "2.5 MB/s") {
		t.Fatal("throughput missing")
	}
}
