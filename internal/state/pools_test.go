package state

import (
	"context"
	"fmt"
	"testing"
	"time"
	"ur-backupos/internal/load"
)

func TestPoolWindowLoadAndClaims(t *testing.T) {
	s, _, _ := vaultFixture(t)
	ctx := context.Background()
	now := time.Date(2026, 10, 29, 2, 0, 0, 0, time.UTC)
	p := JobPool{ID: "night", Zone: "UTC", Hour: 2, WindowMinutes: 60, MaxParallel: 2, CPU: 75, Memory: 85, IOPressure: 10, NetworkMbps: 800, StartGapSeconds: 20, PolicyIDs: []string{"daily"}}
	if err := s.createJobPoolAt(ctx, LocalVaultCaller(), p, now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ClaimNext(ctx, now, 4, time.Minute); err != ErrNoJob {
		t.Fatal("missing load bypass", err)
	}
	sample := load.Sample{At: now, CPU: 90, Memory: 20, IOPressure: 1, NetworkBytesPerSecond: 1, Valid: true}
	if _, err := s.ClaimNextObserved(ctx, now, 4, time.Minute, sample); err != ErrNoJob {
		t.Fatal("busy load bypass", err)
	}
	sample.CPU = 20
	c, err := s.ClaimNextObserved(ctx, now, 4, time.Minute, sample)
	if err != nil {
		t.Fatal(err)
	}
	if c.StartBefore != now.Add(time.Hour) {
		t.Fatal("missing native start deadline")
	}
	if err = s.Resolve(ctx, c, now.Add(time.Second), Outcome{JobID: c.ID, ExecutionID: c.ExecutionID, Status: Committed, Reference: "native-proof", Quiescent: true}); err != nil {
		t.Fatal(err)
	}
}

func testPool() JobPool {
	return JobPool{ID: "night", Zone: "UTC", Hour: 2, WindowMinutes: 60, MaxParallel: 2, CPU: 75, Memory: 85, IOPressure: 10, NetworkMbps: 800, StartGapSeconds: 20, PolicyIDs: []string{"daily"}}
}
func poolSample(now time.Time) load.Sample {
	return load.Sample{At: now, CPU: 20, Memory: 20, IOPressure: 1, NetworkBytesPerSecond: 1, Valid: true}
}
func TestPoolPlanWindowBacklogAndPower(t *testing.T) {
	s, _, _ := vaultFixture(t)
	ctx := context.Background()
	p := testPool()
	now := time.Date(2026, 10, 29, 1, 0, 0, 0, time.UTC)
	if e := s.CreateSchedule(ctx, Schedule{ID: "old", PolicyID: "daily", Zone: "UTC", Hour: 0}); e != nil {
		t.Fatal(e)
	}
	if e := s.createJobPoolAt(ctx, LocalVaultCaller(), p, now); e != nil {
		t.Fatal(e)
	}
	o, e := s.PowerObservation(ctx, now)
	if e != nil || o.Queued != 0 || o.DeferredQueued != 1 || o.MissedPoolWindows != 0 || o.NextWorkAt == nil || !o.NextWorkAt.Equal(now.Add(time.Hour)) {
		t.Fatal("future pool wake", o, e)
	}
	if e = s.PlanDue(ctx, now); e != nil {
		t.Fatal(e)
	}
	inv, _ := s.Inventory(ctx)
	if len(inv) != 1 {
		t.Fatal("individual schedule bypassed pool")
	}
	// Controller misses the whole window. Existing backlog is retained, no duplicate.
	now = now.Add(3 * time.Hour)
	for i := 0; i < 2; i++ {
		if e = s.PlanDue(ctx, now); e != nil {
			t.Fatal(e)
		}
	}
	inv, _ = s.Inventory(ctx)
	if len(inv) != 1 {
		t.Fatal("duplicate backlog")
	}
	o, e = s.PowerObservation(ctx, now)
	if e != nil || o.MissedPoolWindows != 1 || o.DeferredQueued != 1 {
		t.Fatal("missed work hidden", o, e)
	}
	if _, e = s.ClaimNextObserved(ctx, now, 4, time.Minute, poolSample(now)); e != ErrNoJob {
		t.Fatal("late start", e)
	}
	next := now.Add(22 * time.Hour)
	if e = s.PlanDue(ctx, next); e != nil {
		t.Fatal(e)
	}
	inv, _ = s.Inventory(ctx)
	if len(inv) != 1 {
		t.Fatal("backlog duplicated next day")
	}
	c, e := s.ClaimNextObserved(ctx, next, 4, time.Minute, poolSample(next))
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Resolve(ctx, c, next.Add(time.Second), Outcome{JobID: c.ID, ExecutionID: c.ExecutionID, Status: Committed, Reference: "proof", Quiescent: true}); e != nil {
		t.Fatal(e)
	}
	o, e = s.PowerObservation(ctx, next.Add(2*time.Second))
	if e != nil || o.MissedPoolWindows != 0 || o.Queued != 0 || o.NextWorkAt == nil || !o.NextWorkAt.Equal(next.Add(24*time.Hour)) {
		t.Fatal("completed window wake", o, e)
	}
}
func TestPoolNewBacklogCreatedForMissedWindow(t *testing.T) {
	s, _, _ := vaultFixture(t)
	ctx := context.Background()
	p := testPool()
	now := time.Date(2026, 10, 29, 1, 0, 0, 0, time.UTC)
	if _, e := s.db.Exec("DELETE FROM job_runs;DELETE FROM jobs"); e != nil {
		t.Fatal(e)
	}
	if e := s.createJobPoolAt(ctx, LocalVaultCaller(), p, now); e != nil {
		t.Fatal(e)
	}
	if e := s.PlanDue(ctx, now.Add(3*time.Hour)); e != nil {
		t.Fatal(e)
	}
	inv, e := s.Inventory(ctx)
	if e != nil || len(inv) != 1 || inv[0].State != "queued" {
		t.Fatal("lost missed backup", e)
	}
}
func TestPoolAdmissionConcurrencySpacingAndRestart(t *testing.T) {
	s, dir, _ := vaultFixture(t)
	ctx := context.Background()
	p := testPool()
	now := time.Date(2026, 10, 29, 2, 0, 0, 0, time.UTC)
	for _, id := range []string{"second", "third"} {
		for _, e := range []error{s.CreateSource(ctx, Source{ID: id, Kind: "linux"}), s.CreateTarget(ctx, Target{ID: id, Kind: "local"}), s.CreatePolicy(ctx, Policy{ID: id, SourceID: id, TargetID: id})} {
			if e != nil {
				t.Fatal(e)
			}
		}
		p.PolicyIDs = append(p.PolicyIDs, id)
	}
	if e := s.createJobPoolAt(ctx, LocalVaultCaller(), p, now.Add(-time.Hour)); e != nil {
		t.Fatal(e)
	}
	if e := s.PlanDue(ctx, now); e != nil {
		t.Fatal(e)
	}
	c, e := s.ClaimNextObserved(ctx, now, 8, time.Minute, poolSample(now))
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.ClaimNextObserved(ctx, now.Add(19*time.Second), 8, time.Minute, poolSample(now.Add(19*time.Second))); e != ErrNoJob {
		t.Fatal("spacing bypass", e)
	}
	later := now.Add(20 * time.Second)
	if _, e = s.ClaimNextObserved(ctx, later, 8, time.Minute, poolSample(later)); e != nil {
		t.Fatal(e)
	}
	later = now.Add(40 * time.Second)
	if _, e = s.ClaimNextObserved(ctx, later, 8, time.Minute, poolSample(later)); e != ErrNoJob {
		t.Fatal("parallel cap bypass", e)
	}
	s.Close()
	s, e = Open(ctx, dir)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	// Reconciliation must run even outside the window and without load data.
	r, e := s.ClaimNext(ctx, now.Add(2*time.Hour), 8, time.Minute)
	if e != nil || !r.Reconciling {
		t.Fatal("recovery gated by pool", e)
	}
	if e = s.Resolve(ctx, c, now.Add(2*time.Hour), Outcome{JobID: c.ID, ExecutionID: c.ExecutionID, Status: Absent, Quiescent: true}); e == nil {
		t.Fatal("stale owner unlocked")
	}
}
func TestPoolRecheckDefersWithoutAttemptAndProtectsClaims(t *testing.T) {
	s, _, _ := vaultFixture(t)
	ctx := context.Background()
	p := testPool()
	now := time.Date(2026, 10, 29, 2, 59, 40, 0, time.UTC)
	if e := s.createJobPoolAt(ctx, LocalVaultCaller(), p, now); e != nil {
		t.Fatal(e)
	}
	c, e := s.ClaimNextObserved(ctx, now, 4, time.Minute, poolSample(now))
	if e != nil {
		t.Fatal(e)
	}
	busy := poolSample(now.Add(time.Second))
	busy.CPU = 90
	if allowed, e := s.ExecutionPermitted(ctx, c, now.Add(time.Second), busy); e != nil || allowed {
		t.Fatal("load changed", e)
	}
	closed := now.Add(20 * time.Second)
	if allowed, e := s.ExecutionPermitted(ctx, c, closed, poolSample(closed)); e != nil || allowed {
		t.Fatal("window changed", e)
	}
	absent := Outcome{JobID: c.ID, ExecutionID: c.ExecutionID, Status: Absent, Quiescent: true}
	wrong := c
	wrong.Token = "wrong"
	if e = s.DeferUnstarted(ctx, wrong, closed, absent); e == nil {
		t.Fatal("foreign token deferred")
	}
	if e = s.DeferUnstarted(ctx, c, closed, absent); e != nil {
		t.Fatal(e)
	}
	inv, _ := s.Inventory(ctx)
	if len(inv) != 1 || inv[0].Attempt != 0 || inv[0].ExecutionID != "" || inv[0].State != "queued" {
		t.Fatal("unused attempt consumed")
	}
	var locks int
	s.db.QueryRow("SELECT count(*) FROM job_locks").Scan(&locks)
	if locks != 0 {
		t.Fatal("unstarted locks retained")
	}
}
func TestPoolMembershipGuardsAndDirectEnqueue(t *testing.T) {
	s, _, _ := vaultFixture(t)
	ctx := context.Background()
	p := testPool()
	now := time.Now().UTC()
	p.Hour = (now.Hour() + 2) % 24
	if e := s.createJobPoolAt(ctx, LocalVaultCaller(), p, now); e != nil {
		t.Fatal(e)
	}
	if e := s.Enqueue(ctx, Job{ID: "manual", PolicyID: "daily"}); e != nil {
		t.Fatal(e)
	}
	if _, e := s.ClaimNextObserved(ctx, now, 4, time.Minute, poolSample(now)); e != ErrNoJob {
		t.Fatal("manual enqueue bypass", e)
	}
	duplicate := p
	duplicate.ID = "other"
	if e := s.createJobPoolAt(ctx, LocalVaultCaller(), duplicate, now); e == nil {
		t.Fatal("policy in two pools")
	}
	var count int
	s.db.QueryRow("SELECT count(*) FROM job_pools").Scan(&count)
	if count != 1 {
		t.Fatal("failed pool persisted")
	}
	if _, e := s.db.Exec("DELETE FROM pool_jobs WHERE job_id='manual'"); e != nil {
		t.Fatal(e)
	}
	if _, e := s.ClaimNextObserved(ctx, now, 4, time.Minute, poolSample(now)); e == nil {
		t.Fatal("missing link not rejected", e)
	}
}
func TestPoolRejectsInFlightAndAuditRollback(t *testing.T) {
	s, _, _ := vaultFixture(t)
	ctx := context.Background()
	now := time.Now().UTC()
	p := testPool()
	_ = mustClaim(t, s, now)
	if e := s.createJobPoolAt(ctx, LocalVaultCaller(), p, now); e == nil {
		t.Fatal("adopted active execution")
	}
	var n int
	s.db.QueryRow("SELECT count(*) FROM job_pools").Scan(&n)
	if n != 0 {
		t.Fatal("active adoption persisted")
	}
}
func TestPoolDSTMidnightAndValidation(t *testing.T) {
	p := testPool()
	p.Zone = "Europe/Berlin"
	p.Minute = 30
	spring := time.Date(2026, 3, 29, 1, 0, 0, 0, time.UTC)
	w, e := p.Window(spring)
	if e != nil || !w.Open || !w.Start.Equal(spring) {
		t.Fatal("DST gap", w, e)
	}
	fall := time.Date(2026, 10, 25, 0, 30, 0, 0, time.UTC)
	w, e = p.Window(fall)
	if e != nil || !w.Open || !w.Start.Equal(fall) {
		t.Fatal("DST repeat", w, e)
	}
	p.Zone = "UTC"
	p.Hour = 23
	p.Minute = 30
	p.WindowMinutes = 120
	w, e = p.Window(time.Date(2026, 10, 30, 0, 30, 0, 0, time.UTC))
	if e != nil || !w.Open || w.Day != "2026-10-29" {
		t.Fatal("midnight window", w, e)
	}
	for _, change := range []func(*JobPool){func(p *JobPool) { p.PolicyIDs = append(p.PolicyIDs, p.PolicyIDs[0]) }, func(p *JobPool) { p.CPU = 100 }, func(p *JobPool) { p.StartGapSeconds = 0 }, func(p *JobPool) { p.WindowMinutes = 721 }, func(p *JobPool) { p.MaxParallel = 9 }} {
		bad := testPool()
		change(&bad)
		if bad.valid() {
			t.Fatal("invalid pool accepted")
		}
	}
}

func TestPoolRecoveryAuditQuotaAndWitness(t *testing.T) {
	lowLedgers(t)
	s, _, _ := vaultFixture(t)
	ctx := context.Background()
	p := testPool()
	now := time.Now().UTC()
	before, _ := s.VaultAudit(ctx, LocalVaultCaller())
	if _, e := s.db.Exec("UPDATE vault_config SET recovery_pending=1"); e != nil {
		t.Fatal(e)
	}
	if e := s.createJobPoolAt(ctx, LocalVaultCaller(), p, now); e == nil {
		t.Fatal("recovery pool write")
	}
	after, _ := s.VaultAudit(ctx, LocalVaultCaller())
	if len(before) != len(after) {
		t.Fatal("recovery denial wrote event")
	}
	if _, e := s.db.Exec("UPDATE vault_config SET recovery_pending=0"); e != nil {
		t.Fatal(e)
	}
	if _, e := s.db.Exec("WITH RECURSIVE n(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM n WHERE x<8192) INSERT OR IGNORE INTO vault_events SELECT x,1900000000,'local-admin','','','browser.login',1 FROM n"); e != nil {
		t.Fatal(e)
	}
	if e := s.createJobPoolAt(ctx, LocalVaultCaller(), p, now); e == nil {
		t.Fatal("pool without audit")
	}
	var count int
	s.db.QueryRow("SELECT count(*) FROM job_pools").Scan(&count)
	if count != 0 {
		t.Fatal("partial pool persisted")
	}
}

func TestPoolCapacityAndClockRollback(t *testing.T) {
	s, _, _ := vaultFixture(t)
	ctx := context.Background()
	p := testPool()
	now := time.Date(2026, 10, 29, 1, 0, 0, 0, time.UTC)
	for i := 0; i < maxJobPools; i++ {
		id := fmt.Sprintf("plan-%02d", i)
		if e := s.CreatePolicy(ctx, Policy{ID: id, SourceID: "nas-1", TargetID: "local-1"}); e != nil {
			t.Fatal(e)
		}
		p.ID = id
		p.PolicyIDs = []string{id}
		if e := s.createJobPoolAt(ctx, LocalVaultCaller(), p, now); e != nil {
			t.Fatal(e)
		}
	}
	p.ID = "overflow"
	p.PolicyIDs = []string{"daily"}
	if e := s.createJobPoolAt(ctx, LocalVaultCaller(), p, now); e == nil {
		t.Fatal("pool quota bypass")
	}
	var count int
	s.db.QueryRow("SELECT count(*) FROM pool_members WHERE policy_id='daily'").Scan(&count)
	if count != 0 {
		t.Fatal("quota left member")
	}
	if _, e := s.db.Exec("UPDATE job_pools SET last_date='2026-10-31'"); e != nil {
		t.Fatal(e)
	}
	o, e := s.PowerObservation(ctx, now)
	if e != nil || !o.ScheduleClockInvalid {
		t.Fatal("clock rollback ignored", e)
	}
}

func TestPoolTomorrowWatermarkBlocksPowerAfterClockRollback(t *testing.T) {
	s, _, _ := vaultFixture(t)
	ctx := context.Background()
	now := time.Date(2026, 10, 29, 4, 0, 0, 0, time.UTC)
	if e := s.createJobPoolAt(ctx, LocalVaultCaller(), testPool(), now); e != nil {
		t.Fatal(e)
	}
	if _, e := s.db.Exec("UPDATE job_pools SET last_date='2026-10-30'"); e != nil {
		t.Fatal(e)
	}
	o, e := s.PowerObservation(ctx, now)
	if e != nil || !o.ScheduleClockInvalid {
		t.Fatal("future next-day watermark hidden", o, e)
	}
}
