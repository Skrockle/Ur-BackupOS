package server

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/poolusage"
	"ur-backupos/internal/secrets"
	"ur-backupos/internal/spool"
	"ur-backupos/internal/testsupport"
)

const targetPoolBlock = `,"pool":{"engine":"RustFS","version":"1.0.7","ready":true,"read_quorum":true,"write_quorum":true,"missing_drives":0,"unavailable_drives":0,"sets":[{"slots":[1,2]}],"bucket_details":[{"name":"ubos-alpha","size_bytes":2500000000000,"objects":1234,"quota_bytes":5000000000000,"lock_mode":"COMPLIANCE","lock_days":14,"versioning":"Enabled"}]}`

func targetObservation(now time.Time, pool string) string {
	return fmt.Sprintf(`{"version":3,"observed_at":%q,"devices":[{"slot":1,"state":"online","replacement":false},{"slot":2,"state":"online","replacement":false}]%s}`, now.UTC().Format(time.RFC3339), pool)
}

func TestTargetShowsBucketFactsAndHandsQuotaToHelper(t *testing.T) {
	path := newStorageObservationFixturePath(t)
	if err := os.WriteFile(path, []byte(targetObservation(time.Now(), targetPoolBlock)), 0o600); err != nil {
		t.Fatal(err)
	}
	spool := filepath.Join(testsupport.TempDir(t), "quota")
	if err := os.Mkdir(spool, 0o700); err != nil {
		t.Fatal(err)
	}
	f := browserFixtureWithConfig(t, false, false, func(c *Config) { c.StorageObservationFile = path; c.QuotaSpoolDir = spool })
	f.server.browser.targetBuckets = map[string][]string{"alpha": {"ubos-alpha"}}
	admin := catalogBrowserLogin(t, f, "admin")
	code, body := catalogBrowserCall(t, f, admin, "GET", "/admin/targets", nil)
	if code != 200 || !strings.Contains(body, "RustFS · ubos-alpha") || !strings.Contains(body, "2.5 TB of 5.0 TB") {
		t.Fatalf("target list %d", code)
	}
	code, body = catalogBrowserCall(t, f, admin, "GET", "/admin/targets/detail?id=alpha", nil)
	for _, want := range []string{"ubos-alpha", "1,234", "COMPLIANCE · 14 days", "Active", "Set limit"} {
		if code != 200 || !strings.Contains(body, want) {
			t.Fatalf("detail %d lacks %q", code, want)
		}
	}
	// A pool target is registered as S3, but its bucket lies in this appliance.
	if targetKindLabel("s3", []string{"ubos-alpha"}) != targetKindLabels["local"] || targetKindLabel("s3", nil) != targetKindLabels["s3"] {
		t.Fatal("own and external S3 targets mixed up")
	}
	for _, page := range []string{"/admin/targets", "/admin/targets/detail?id=alpha"} {
		if _, body := catalogBrowserCall(t, f, admin, "GET", page, nil); !strings.Contains(body, "Internal storage") || strings.Contains(body, "External S3 storage") {
			t.Fatal("own pool shown as external storage", page)
		}
	}
	post := func(c catalogBrowserSession, id, limit, unit string) int {
		code, _ := catalogBrowserCall(t, f, c, "POST", "/admin/targets/quota", url.Values{"csrf": {c.csrf}, "id": {id}, "limit": {limit}, "unit": {unit}})
		return code
	}
	if code := post(admin, "alpha", "0.5", "GB"); code != 400 {
		t.Fatal("below 1 GB accepted", code)
	}
	if code := post(admin, "hidden", "1", "TB"); code != 404 {
		t.Fatal("target without bucket accepted", code)
	}
	if code := post(admin, "alpha", "1,5", "TB"); code != 303 {
		t.Fatal("quota", code)
	}
	var q quotaRequest
	data, err := os.ReadFile(filepath.Join(spool, "request.json"))
	if err != nil || json.Unmarshal(data, &q) != nil || q.Action != "set" || q.Bucket != "ubos-alpha" || q.QuotaBytes != 1_500_000_000_000 {
		t.Fatalf("request %s %v", data, err)
	}
	if code := post(admin, "alpha", "0", "TB"); code != 303 {
		t.Fatal("clear", code)
	}
	data, _ = os.ReadFile(filepath.Join(spool, "request.json"))
	if json.Unmarshal(data, &q) != nil || q.Action != "clear" || q.QuotaBytes != 0 {
		t.Fatalf("clear request %s", data)
	}
	os.WriteFile(filepath.Join(spool, "status.json"), []byte(`{"state":"failed","bucket":"ubos-alpha","quota_bytes":0,"at":"2026-12-19T20:00:00Z","error":"HTTP 500"}`), 0o600)
	if _, body = catalogBrowserCall(t, f, admin, "GET", "/admin/targets/detail?id=alpha", nil); !strings.Contains(body, "Failed") {
		t.Fatal("helper failure not shown")
	}
	op := catalogBrowserLogin(t, f, "operator")
	if code := post(op, "alpha", "1", "TB"); code != 403 {
		t.Fatal("operator", code)
	}
}

func TestStoragePoolRejectsBadBucketDetails(t *testing.T) {
	now := time.Now()
	for name, bucket := range map[string]string{
		"uppercase":   `{"name":"UBOS"}`,
		"governance?": `{"name":"ubos-a","lock_mode":"LEGAL"}`,
		"zero days":   `{"name":"ubos-a","lock_days":0}`,
		"versioning":  `{"name":"ubos-a","versioning":"On"}`,
		"duplicate":   `{"name":"ubos-a"},{"name":"ubos-a"}`,
		"unknown key": `{"name":"ubos-a","owner":"x"}`,
	} {
		path := newStorageObservationFixturePath(t)
		pool := strings.Replace(targetPoolBlock, `[{"name":"ubos-alpha","size_bytes":2500000000000,"objects":1234,"quota_bytes":5000000000000,"lock_mode":"COMPLIANCE","lock_days":14,"versioning":"Enabled"}]`, "["+bucket+"]", 1)
		os.WriteFile(path, []byte(targetObservation(now, pool)), 0o600)
		if _, err := readStorageObservation(path); err == nil {
			t.Fatalf("%s accepted", name)
		}
	}
}

func TestParseQuota(t *testing.T) {
	for in, want := range map[[2]string]uint64{{"", "TB"}: 0, {"0", "GB"}: 0, {"1", "GB"}: 1e9, {"2.5", "TB"}: 2.5e12, {"1000", "TB"}: 1e15} {
		if got, ok := parseQuota(in[0], in[1]); !ok || got != want {
			t.Fatalf("%v: %d %v", in, got, ok)
		}
	}
	for _, in := range [][2]string{{"0.9", "GB"}, {"1001", "TB"}, {"-1", "TB"}, {"x", "TB"}, {"1", "PB"}, {"NaN", "TB"}} {
		if _, ok := parseQuota(in[0], in[1]); ok {
			t.Fatalf("%v accepted", in)
		}
	}
}

// On the appliance the helper measures. Until its first round the page names the
// limit of the setup as chosen, and a change counts from the moment it is read back.
func TestLimitOfANewTarget(t *testing.T) {
	spoolDir := filepath.Join(testsupport.TempDir(t), "quota")
	if err := os.Mkdir(spoolDir, 0o700); err != nil {
		t.Fatal(err)
	}
	h, err := newQuotaHandoff(spoolDir)
	if err != nil {
		t.Fatal(err)
	}
	runtime := testsupport.TempDir(t)
	o := &computerSetupOwner{cfg: Config{AgentPlans: &AgentPlans{RuntimeDirectory: runtime}}}
	if err = secrets.InitializeIdentity(filepath.Join(runtime, "pc")); err != nil {
		t.Fatal(err)
	}
	recipient, err := os.ReadFile(filepath.Join(runtime, "pc/recipient.txt"))
	if err != nil {
		t.Fatal(err)
	}
	request := computerRequest(t, filepath.Join(runtime, "request"), filepath.Join(runtime, "pc/recipient.txt"), strings.TrimSpace(string(recipient)))
	if err = o.save(ComputerSetup{Format: 1, Name: "annas-pc", Platform: "linux", Request: request, SourcePath: "/home/anna", RetentionDays: 14, QuotaBytes: 20_000_000_000, Hour: 2, Zone: "Europe/Berlin"}); err != nil {
		t.Fatal(err)
	}
	b := &browserUI{quota: h, computers: o, bucketUsageFile: filepath.Join(runtime, "usage.json")}
	v := browserView{CanManage: true, Language: "de"}
	form := func() *browserQuotaForm {
		observed, at := b.observedBuckets()
		return b.quotaForm(v, "pool-annas-pc", []string{"ubos-s-annas-pc"}, observed, at)
	}
	expect := func(chosen bool, current string) {
		t.Helper()
		if f := form(); f.Chosen != chosen || f.Current != current {
			t.Fatalf("%v %q", f.Chosen, f.Current)
		}
	}
	expect(true, "20,0 GB")
	write := func(quota uint64, at time.Time) {
		size := uint64(1_500_000_000)
		if err := spool.Write(b.bucketUsageFile, poolusage.Status{At: at, Buckets: []poolusage.Bucket{{Name: "ubos-s-annas-pc", SizeBytes: &size, QuotaBytes: &quota}}}, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC()
	write(20_000_000_000, now.Add(-time.Minute))
	expect(false, "20,0 GB")
	if err = spool.Write(filepath.Join(spoolDir, "status.json"), quotaStatus{State: "done", Bucket: "ubos-s-annas-pc", QuotaBytes: 30_000_000_000, At: now}, 0o600); err != nil {
		t.Fatal(err)
	}
	expect(false, "30,0 GB")
	write(0, now.Add(time.Second))
	expect(false, "Kein Limit")
	write(20_000_000_000, now.Add(-3*time.Hour)) // too old to say anything
	expect(false, "30,0 GB")
	if f := b.quotaForm(v, "pool-other", []string{"ubos-s-other"}, nil, time.Time{}); f.Chosen || f.Current != "Unbekannt" {
		t.Fatalf("%+v", f)
	}
}
