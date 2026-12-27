package state

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/agentwire"
)

// fillYears writes what eight computers leave behind with one backup a day:
// the rows of every growing table, with the lengths of a real appliance (nine
// ledger entries for one backup, measured on 97 jobs), a sign-in and sign-out
// a day, a restore a month for each computer and a certificate renewal a day.
func fillYears(t testing.TB, s *Store, years int, now time.Time) {
	t.Helper()
	days := years * 365
	start := now.Add(-time.Duration(days) * 24 * time.Hour).Truncate(time.Second)
	tx, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	const (
		computers = "WITH RECURSIVE c(c) AS (SELECT 1 UNION ALL SELECT c+1 FROM c WHERE c<8)"
		perDay    = computers + ",d(d) AS (SELECT 0 UNION ALL SELECT d+1 FROM d WHERE d<?-1)"
		job       = "printf('%064x',d*8+c)"
		execution = "printf('%032x',d*8+c)"
		hash      = "printf('%064x',c*1000000+d)"
	)
	do := func(query string, args ...any) {
		t.Helper()
		if _, err := tx.Exec(query, args...); err != nil {
			t.Fatal(query, err)
		}
	}
	at, day := start.Unix(), int64(86400)
	do(computers + " INSERT INTO sources SELECT 'computer-'||c,'windows' FROM c")
	do(computers + " INSERT INTO targets SELECT 'computer-'||c||'-target','s3' FROM c")
	do(computers + " INSERT INTO policies SELECT 'computer-'||c||'-plan','computer-'||c,'computer-'||c||'-target' FROM c")
	do(computers + " INSERT INTO identities SELECT 'computer-'||c||'-agent','agent','active',0,'' FROM c")
	do(computers + " INSERT INTO identity_sources SELECT 'computer-'||c||'-agent','computer-'||c FROM c")
	do(computers + " INSERT INTO identity_repositories SELECT 'computer-'||c||'-agent','computer-'||c||'-target' FROM c")
	do(perDay+" INSERT INTO identity_credentials SELECT "+hash+",'computer-'||c||'-agent',?+d*?,?+d*?+86400,CASE WHEN d=?-1 THEN 0 ELSE ?+d*?+80000 END FROM d,c", days, at, day, at, day, days, at, day)
	do(perDay+" INSERT INTO identity_invitations SELECT printf('%064x',c*1000000+d+7),'computer-'||c||'-agent',"+hash+",?+d*?,?+d*?+86400,?+d*?+1,?+d*?+301,1,NULL FROM d,c", days, at, day, at, day, at, day, at, day)
	do(perDay+",e(e) AS (SELECT 0 UNION ALL SELECT 1) INSERT INTO identity_events(occurred,actor,subject,action) SELECT ?+d*?,'computer-'||c||'-agent','computer-'||c||'-agent',CASE e WHEN 0 THEN 'credential.rotation-prepared' ELSE 'credential.rotated' END FROM d,c,e ORDER BY d,c,e", days, at, day)
	do(perDay+" INSERT INTO jobs SELECT "+job+",'computer-'||c||'-plan','queued' FROM d,c", days)
	do(perDay+" INSERT INTO job_runs(job_id,kind,state,attempt,execution_id,backend_ref) SELECT "+job+",'backup','succeeded',1,"+execution+","+hash+" FROM d,c", days)
	for d := range days {
		for c := 1; c <= 8; c++ {
			status := agentwire.Status{ProtocolVersion: agentwire.Version, JobID: fmt.Sprintf("%064x", d*8+c), ExecutionID: fmt.Sprintf("%032x", d*8+c), Sequence: 12, Phase: "ended", FilesObserved: 400000, BytesObserved: 500000000000}
			payload, err := json.Marshal(status)
			if err != nil {
				t.Fatal(err)
			}
			do("INSERT INTO agent_dispatches VALUES(?,?,?,?,?,12,?,?)", status.ExecutionID, status.JobID, fmt.Sprintf("computer-%d-plan", c), fmt.Sprintf("computer-%d-agent", c), fmt.Sprintf("%032x", d), snapshotHash(payload), string(payload))
		}
	}
	do(perDay+" INSERT INTO execution_admissions SELECT "+job+","+execution+",(?+d*?+3600)*1000000000 FROM d,c", days, at, day)
	do(perDay+" INSERT INTO job_times SELECT "+job+",?+d*?+600 FROM d,c", days, at, day)
	do(perDay+" INSERT INTO backup_stats SELECT "+job+",?+d*?,?+d*?+600,500000000000,2000000000,400000 FROM d,c", days, at, day, at, day)
	do(perDay+",e(e) AS (SELECT 0 UNION ALL SELECT e+1 FROM e WHERE e<8) INSERT INTO vault_events(occurred,actor,subject,job_id,action,accepted) SELECT ?+d*?+e,'job-worker','computer-'||c||'-repository-password',"+job+",'secret.released',1 FROM d,c,e ORDER BY d,c,e", days, at, day)
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

// The sizes named in the decision document.
func TestStateFileGrowsWithinItsLimit(t *testing.T) {
	for _, years := range []int{1, (volumeYears + 1) / 2} {
		s, _ := testStore(t)
		fillYears(t, s, years, time.Now().UTC())
		size := stateFileSize(t, s)
		t.Logf("%d years: %d bytes", years, size)
		if size > int64(years)*14<<20 {
			t.Errorf("%d years need %d bytes", years, size)
		}
		s.Close()
	}
}

func stateFileSize(t testing.TB, s *Store) int64 {
	t.Helper()
	var pages int64
	if err := s.db.QueryRow("PRAGMA page_count").Scan(&pages); err != nil {
		t.Fatal(err)
	}
	return pages * pageBytes
}

// Ten years of eight computers fit, open again, are copied and leave room.
func TestTenYearsOfEightComputersFit(t *testing.T) {
	s, dir, key := vaultFixture(t)
	ctx, now := context.Background(), time.Now().UTC()
	if err := s.PutVaultSecret(ctx, LocalVaultCaller(), secretSpec(), 0, []byte("synthetic")); err != nil {
		t.Fatal(err)
	}
	fillYears(t, s, volumeYears, now)
	size := stateFileSize(t, s)
	var steps []any
	step := func(name string, from time.Time) {
		steps = append(steps, name, time.Since(from).Round(time.Millisecond))
	}
	from := time.Now()
	s.Close()
	s, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	step("open", from)
	use, err := s.LedgerUsage(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range use {
		t.Logf("%-22s %9d of %9d (%d %%)", u.Name, u.Used, u.Limit, u.Percent())
		if u.Warn() {
			t.Errorf("%s needs attention after ten years", u.Name)
		}
	}
	from = time.Now()
	if _, err = s.Snapshot(ctx); err != nil {
		t.Fatal(err)
	}
	step("snapshot", from)
	from = time.Now()
	if all, err := s.Inventory(ctx); err != nil || len(all) != volumeYears*2920+1 {
		t.Fatal("inventory cut off", len(all), err)
	}
	step("inventory", from)
	from = time.Now()
	if one, ok, err := s.JobRecord(ctx, fmt.Sprintf("%064x", 9)); err != nil || !ok || one.State != "succeeded" || !one.StartBeforeKnown {
		t.Fatal(one, ok, err)
	}
	if _, ok, err := s.JobRecord(ctx, "unknown"); err != nil || ok {
		t.Fatal("unknown job", ok, err)
	}
	step("one job", from)
	from = time.Now()
	_, observed := s.ObserveJobStates(ctx)
	step(fmt.Sprint("counts ", observed), from)
	from = time.Now()
	if _, _, err = s.VaultAuditPage(ctx, LocalVaultCaller(), AuditQuery{Limit: 25}); err != nil {
		t.Fatal(err)
	}
	step("audit page", from)
	from = time.Now()
	if _, _, err = s.VaultAuditPage(ctx, LocalVaultCaller(), AuditQuery{Prefix: "computer-3", Limit: 25}); err != nil {
		t.Fatal(err)
	}
	step("audit search", from)
	from = time.Now()
	if err = s.NoteIdentityDenial(ctx, Denied{}, now); err != nil {
		t.Fatal(err)
	}
	step("new entry", from)
	from = time.Now()
	claim := mustClaim(t, s, now)
	step("claim", from)
	from = time.Now()
	if err = s.UseJobSecret(ctx, claim, VaultReference{ID: "nas-password", Version: 1}, key, func(io.Reader) error { return nil }); err != nil {
		t.Fatal(err)
	}
	step("key release", from)
	from = time.Now()
	admin := VaultCaller{Principal: access.Principal{ID: "chef", Role: access.Administrator}, Fingerprint: strings.Repeat("b", 64), Bootstrap: true}
	if err = s.RecordBrowserEvent(ctx, admin, "browser.login"); err != nil {
		t.Fatal(err)
	}
	step("sign-in entry", from)
	from = time.Now()
	copied := filepath.Join(t.TempDir(), "copy")
	if err = s.Backup(ctx, copied); err != nil {
		t.Fatal(err)
	}
	step("copy", from)
	info, err := os.Stat(filepath.Join(copied, "state.db"))
	if err != nil || info.Size() > maxDatabaseBytes {
		t.Fatal("copy too large", err)
	}
	t.Log("bytes", size, steps)
}

func fillVaultEvents(t *testing.T, s *Store, until int64, from time.Time, step time.Duration) {
	t.Helper()
	if _, err := s.db.Exec("WITH RECURSIVE n(v) AS (SELECT (SELECT max(seq) FROM vault_events)+1 UNION ALL SELECT v+1 FROM n WHERE v<?) INSERT INTO vault_events SELECT v,?+v*?,'job-worker','nas-password','','secret.stored',1 FROM n", until, from.Unix(), int64(step/time.Second)); err != nil {
		t.Fatal(err)
	}
}

// A ledger that runs full stops releasing keys first. People still get in.
func TestFullLedgerKeepsRoomForPeople(t *testing.T) {
	lowLedgers(t)
	s, _, key := vaultFixture(t)
	defer s.Close()
	ctx, now := context.Background(), time.Now().UTC()
	if err := s.PutVaultSecret(ctx, LocalVaultCaller(), secretSpec(), 0, []byte("synthetic")); err != nil {
		t.Fatal(err)
	}
	claim := mustClaim(t, s, now)
	fillVaultEvents(t, s, 7168, now.Add(-time.Hour), 0)
	if err := s.UseJobSecret(ctx, claim, VaultReference{ID: "nas-password", Version: 1}, key, func(io.Reader) error { return nil }); err == nil {
		t.Fatal("key released into the reserve")
	}
	if err := s.NoteIdentityDenial(ctx, Denied{}, now); err != ErrLedgerFull {
		t.Fatal("rejected callers use up the reserve", err)
	}
	marker := filepath.Join(s.Directory(), fullMarker)
	if _, err := os.Lstat(marker); err != nil {
		t.Fatal("the console cannot name the reason", err)
	}
	admin := VaultCaller{Principal: access.Principal{ID: "chef", Role: access.Administrator}, Fingerprint: strings.Repeat("b", 64), Bootstrap: true}
	if err := s.RecordBrowserEvent(ctx, admin, "browser.login"); err != nil {
		t.Fatal("administrator locked out", err)
	}
	fillVaultEvents(t, s, 8192, now.Add(-time.Hour), 0)
	if err := s.RecordBrowserEvent(ctx, admin, "browser.login"); err != ErrLedgerFull {
		t.Fatal("reason not named", err)
	}
	if _, err := os.Lstat(marker); err != nil {
		t.Fatal(err)
	}
	// The witness took the entries: the notice goes with the next change.
	if _, err := s.db.Exec("DELETE FROM vault_events WHERE seq<=8000"); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordBrowserEvent(ctx, admin, "browser.login"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(marker); !os.IsNotExist(err) {
		t.Fatal("notice stays", err)
	}
}

// A rejected caller that keeps asking must not fill the ledger: all attempts
// are counted, few get an entry.
func TestRejectedCallersCannotFillTheLedger(t *testing.T) {
	s, _, _ := vaultFixture(t)
	defer s.Close()
	ctx, now := context.Background(), time.Now().UTC()
	entries := func() (n, counted int) {
		t.Helper()
		if err := s.db.QueryRow("SELECT (SELECT count(*) FROM vault_events WHERE action='identity.denied'),(SELECT count FROM identity_denials)").Scan(&n, &counted); err != nil {
			t.Fatal(err)
		}
		return
	}
	for n := range 100 {
		if err := s.NoteIdentityDenial(ctx, Denied{}, now.Add(time.Duration(n)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	if n, counted := entries(); n != deniedEntries || counted != 100 {
		t.Fatalf("%d entries, %d counted", n, counted)
	}
	if err := s.NoteIdentityDenial(ctx, Denied{}, now.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if n, counted := entries(); n != deniedEntries+1 || counted != 101 {
		t.Fatalf("next hour: %d entries, %d counted", n, counted)
	}
}

func TestAuditPagesReachEveryEntry(t *testing.T) {
	s, _, _ := vaultFixture(t)
	defer s.Close()
	ctx := context.Background()
	fillVaultEvents(t, s, 20000, time.Now().Add(-time.Hour), 0)
	recent, err := s.VaultAudit(ctx, LocalVaultCaller())
	if err != nil || len(recent) != maxAuditRead || recent[0].Sequence != 20000-maxAuditRead+1 || recent[maxAuditRead-1].Sequence != 20000 {
		t.Fatal("newest entries", len(recent), err)
	}
	all, err := s.VaultAuditAll(ctx, LocalVaultCaller())
	if err != nil || len(all) != 20000 {
		t.Fatal("export", len(all), err)
	}
	for i, e := range all {
		if e.Sequence != i+1 {
			t.Fatal("export has a gap at", i)
		}
	}
	page, total, err := s.VaultAuditPage(ctx, LocalVaultCaller(), AuditQuery{Skip: 19990, Limit: 25})
	if err != nil || total != 20000 || len(page) != 10 || page[9].Sequence != 1 {
		t.Fatal("last page", total, len(page), err)
	}
	page, total, err = s.VaultAuditPage(ctx, LocalVaultCaller(), AuditQuery{Prefix: "nas", Skip: 25, Limit: 25})
	if err != nil || total != 19999 || len(page) != 25 || page[0].Sequence != 19975 {
		t.Fatal("search", total, len(page), err)
	}
	if _, total, err = s.VaultAuditPage(ctx, LocalVaultCaller(), AuditQuery{Prefix: "n", Skip: 0, Limit: 25}); err != nil || total != 19999 {
		t.Fatal("prefix", total, err)
	}
	if _, _, err = s.VaultAuditPage(ctx, LocalVaultCaller(), AuditQuery{Limit: maxAuditRead + 1}); err == nil {
		t.Fatal("unbounded read")
	}
}

func TestLedgerUsageWarnsAndEstimates(t *testing.T) {
	lowLedgers(t)
	s, _, _ := vaultFixture(t)
	defer s.Close()
	ctx, now := context.Background(), time.Now().UTC()
	vault := func() LedgerUse {
		t.Helper()
		all, err := s.LedgerUsage(ctx, now)
		if err != nil || len(all) != 6 || all[0].Name != LedgerVaultEvents {
			t.Fatal(all, err)
		}
		return all[0]
	}
	if u := vault(); u.Used != 1 || u.Limit != 8192 || u.FullAt != 0 || u.Warn() {
		t.Fatalf("new ledger: %+v", u)
	}
	// 6553 entries in 273 days: 24 a day, so 1639 more last about 68 days.
	if _, err := s.db.Exec("UPDATE vault_events SET occurred=?", now.Add(-274*24*time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	fillVaultEvents(t, s, 6553, now.Add(-6553*time.Hour), time.Hour)
	u := vault()
	if u.Warn() || u.Percent() != 79 {
		t.Fatalf("below the threshold: %+v", u)
	}
	if left := time.Unix(u.FullAt, 0).Sub(now); left < 67*24*time.Hour || left > 70*24*time.Hour {
		t.Fatalf("estimate: %v", left)
	}
	if _, err := s.db.Exec("INSERT INTO vault_events SELECT 6554,?,'job-worker','','','secret.stored',1", now.Unix()); err != nil {
		t.Fatal(err)
	}
	if u = vault(); !u.Warn() {
		t.Fatalf("no warning: %+v", u)
	}
	// A burst says nothing about the years to come.
	if _, err := s.db.Exec("UPDATE vault_events SET occurred=?", now.Add(-time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	if u = vault(); u.FullAt != 0 {
		t.Fatalf("estimate from one hour: %+v", u)
	}
}
