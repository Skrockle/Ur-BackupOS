package server

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/state"
	"ur-backupos/internal/testsupport"
)

// nightsFixture fills the store with a synthetic history: nine computers, a
// month of nights, failures, gaps and one running backup.
func nightsFixture(t *testing.T, setup func(*Config)) *browserFixture {
	t.Helper()
	f := browserFixtureWithConfig(t, false, false, setup)
	st, ctx := f.server.state, context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC().Truncate(time.Second)
	run := func(id string, at time.Time, status state.OutcomeStatus) {
		tries := 1
		if status == state.Absent {
			tries = 3
		}
		for ; tries > 0; tries-- {
			c, err := st.ClaimNext(ctx, at, 1, time.Minute)
			must(err)
			o := state.Outcome{JobID: c.ID, ExecutionID: c.ExecutionID, Status: status, Quiescent: true}
			if status == state.Committed {
				o.Reference = strings.Repeat("a", 64)
				if strings.HasPrefix(id, "file-01") || strings.HasPrefix(id, "erp-") {
					end := at.Add(20 * time.Second).Unix()
					o.Stats = &state.BackupStats{StartedAt: end - 4350, EndedAt: end, TotalBytes: 1_240_000_000_000, AddedBytes: 3_100_000_000, Files: 48211}
				}
			}
			must(st.Resolve(ctx, c, at.Add(20*time.Second), o))
			at = at.Add(10 * time.Minute)
		}
	}
	start := now.AddDate(0, 0, -31)
	run("alpha", start, state.Committed)
	run("hidden", start.Add(time.Minute), state.Committed)
	f.server.browser.localPlans = map[string]bool{"alpha": true}
	names := []string{"db-01", "erp-buchhaltung", "file-01", "git-01", "mail-01", "nas-lager", "web-01"}
	for i, id := range names {
		f.server.browser.localPlans[id] = id != "mail-01" // not set up
		must(st.CreateSource(ctx, state.Source{ID: id, Kind: "linux"}))
		must(st.CreateTarget(ctx, state.Target{ID: id, Kind: "local"}))
		must(st.CreatePolicy(ctx, state.Policy{ID: id, SourceID: id, TargetID: id}))
		must(st.CreateSchedule(ctx, state.Schedule{ID: id, PolicyID: id, Zone: "UTC", Hour: i, Minute: 15}))
	}
	for day := 27; day >= 0; day-- {
		for i, id := range names[:6] {
			status := state.Committed
			switch {
			case id == "erp-buchhaltung" && (day <= 1 || day == 16):
				status = state.Absent // three times: failed for good
			case id == "nas-lager" && day <= 4, id == "git-01" && day%7 == 3:
				continue // the computer was off
			}
			job := fmt.Sprintf("%s-%02d", id, day)
			must(st.Enqueue(ctx, state.Job{ID: job, PolicyID: id}))
			run(job, now.AddDate(0, 0, -day).Add(time.Duration(i-6)*time.Hour), status)
		}
	}
	must(st.Enqueue(ctx, state.Job{ID: "file-01-now", PolicyID: "file-01"}))
	if _, err := st.ClaimNext(ctx, now, 1, 5*time.Minute); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestOverviewPageShowsNightsWithTextAndLinks(t *testing.T) {
	f := nightsFixture(t, nil)
	admin := catalogBrowserLogin(t, f, "admin")
	code, body := catalogBrowserCall(t, f, admin, "GET", "/admin/overview", nil)
	if code != 200 {
		t.Fatal(code)
	}
	for _, want := range []string{" of 9 machines are protected", `href="/admin/jobs/detail?id=erp-buchhaltung-00"`, "erp-buchhaltung: 2× failed", "nas-lager: no backup since ", "web-01, ", "No data", "Protected, 1.2 TB, 3.1 GB newly stored, 1 h 12 min", "Protected, size and duration unknown", `href="/admin/jobs/detail?id=file-01-now"`} {
		if !strings.Contains(body, want) {
			t.Error("missing", want)
		}
	}
	if strings.Contains(body, "style=") {
		t.Error("inline style is blocked by the content security policy")
	}
	if _, body = catalogBrowserCall(t, f, catalogBrowserLogin(t, f, "operator"), "GET", "/admin/overview", nil); strings.Contains(body, "erp-buchhaltung") || !strings.Contains(body, " of 1 machines") {
		t.Error("foreign machine shown")
	}
}

// Development-only fixture of tools/browser-nights-check.cjs.
func TestBrowserNightsLiveFixture(t *testing.T) {
	manifest := os.Getenv("URBACKUPOS_BROWSER_NIGHTS_FIXTURE")
	if manifest == "" {
		t.Skip("explicit browser fixture not selected")
	}
	if !filepath.IsAbs(manifest) {
		t.Fatal("absolute manifest path required")
	}
	path := newStorageObservationFixturePath(t)
	f := nightsFixture(t, func(c *Config) { c.StorageObservationFile = path })
	poolObservationFixture(t, f, path)
	disks := []map[string]any{
		poolTestDisk("SYSTEM0001", map[string]any{"children": []map[string]any{{"name": "sda1", "type": "part", "mountpoints": []string{"/"}}}}),
		poolTestDisk("OLDLUKS001", map[string]any{"fstype": "crypto_LUKS", "uuid": "0a1b2c3d-0000-4000-8000-0123456789ab"}),
	}
	for i := range 8 {
		disks = append(disks, poolTestDisk(fmt.Sprintf("FREE%04d", i), nil))
	}
	f.server.browser.diskObserver = fakeLsblk{lsblkJSON(t, disks...)}
	f.server.browser.poolHealth = poolHealthFixture(t, 6, 2)
	spool := testsupport.TempDir(t)
	if err := os.Chmod(spool, 0700); err != nil {
		t.Fatal(err)
	}
	var err error
	if f.server.browser.poolSpool, err = newPoolHandoff(spool, "/mnt/pool"); err != nil {
		t.Fatal(err)
	}
	writeLiveBrowserFixture(t, f, manifest)
}
