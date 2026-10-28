package power

import (
	"slices"
	"testing"
	"time"
)

func TestPreviewNeverExecutesAndUnknownEvidenceBlocks(t *testing.T) {
	now := time.Date(2026, 10, 28, 12, 0, 0, 0, time.UTC)
	p := Defaults(Suspend)
	v := Evaluate(now, p, Observation{CapturedAt: now}, Evidence{})
	if v.Candidate || v.CanExecute || !v.ReadOnly || !slices.Contains(v.Blockers, "wake-unqualified") {
		t.Fatal("unknown evidence allowed host transition")
	}
}

func ready() (time.Time, Policy, Observation, Evidence) {
	now := time.Date(2026, 10, 28, 12, 0, 0, 0, time.UTC)
	p := Defaults(Suspend)
	return now, p, Observation{CapturedAt: now}, Evidence{CapturedAt: now, IdleSince: now.Add(-p.IdleFor), QualifiedMode: Suspend, ClockSynced: true, BackendQuiet: true, StorageSafe: true, StateBackupDurable: true, ExternalWakeReady: true, NoInhibitors: true}
}
func TestCandidateWindowReservesWakeLeadAndCapsOffline(t *testing.T) {
	now, p, o, e := ready()
	work := now.Add(2 * time.Hour)
	o.NextWorkAt = &work
	result := Evaluate(now, p, o, e)
	if !result.Candidate || result.CanExecute || result.WakeAt == nil || !result.WakeAt.Equal(work.Add(-p.WakeLead)) {
		t.Fatal("incorrect wake reserve", result)
	}
	o.NextWorkAt = nil
	result = Evaluate(now, p, o, e)
	if !result.Candidate || result.WakeAt == nil || !result.WakeAt.Equal(now.Add(p.MaximumOffline)) {
		t.Fatal("unbounded unscheduled offline period", result)
	}
	work = now.Add(p.WakeLead + p.MinimumSleep - time.Nanosecond)
	o.NextWorkAt = &work
	if Evaluate(now, p, o, e).Candidate {
		t.Fatal("short offline window allowed")
	}
	work = now.Add(p.WakeLead + p.MinimumSleep)
	if !Evaluate(now, p, o, e).Candidate {
		t.Fatal("exact minimum offline window refused")
	}
	work = now
	if v := Evaluate(now, p, o, e); v.Candidate || !slices.Contains(v.Blockers, "work-due") {
		t.Fatal("due work ignored")
	}
}
func TestEveryUnknownOrUnsafeConditionBlocksCandidate(t *testing.T) {
	cases := []struct {
		name   string
		change func(*Policy, *Observation, *Evidence)
	}{
		{"disabled", func(p *Policy, _ *Observation, _ *Evidence) { p.Mode = Disabled }},
		{"unsupported-hibernate", func(p *Policy, _ *Observation, _ *Evidence) { p.Mode = "hibernate" }},
		{"queued", func(_ *Policy, o *Observation, _ *Evidence) { o.Queued = 1 }},
		{"running", func(_ *Policy, o *Observation, _ *Evidence) { o.Active = 1 }},
		{"reconciling", func(_ *Policy, o *Observation, _ *Evidence) { o.Reconciling = 1 }},
		{"failed", func(_ *Policy, o *Observation, _ *Evidence) { o.Failed = 1 }},
		{"locks", func(_ *Policy, o *Observation, _ *Evidence) { o.Locks = 1 }},
		{"recovery", func(_ *Policy, o *Observation, _ *Evidence) { o.RecoveryPending = true }},
		{"audit", func(_ *Policy, o *Observation, _ *Evidence) { o.AuditPending = true }},
		{"schedule-rollback", func(_ *Policy, o *Observation, _ *Evidence) { o.ScheduleClockInvalid = true }},
		{"state-stale", func(_ *Policy, o *Observation, _ *Evidence) { o.CapturedAt = o.CapturedAt.Add(-6 * time.Second) }},
		{"state-future", func(_ *Policy, o *Observation, _ *Evidence) { o.CapturedAt = o.CapturedAt.Add(time.Nanosecond) }},
		{"host-stale", func(_ *Policy, _ *Observation, e *Evidence) { e.CapturedAt = e.CapturedAt.Add(-6 * time.Second) }},
		{"host-future", func(_ *Policy, _ *Observation, e *Evidence) { e.CapturedAt = e.CapturedAt.Add(time.Nanosecond) }},
		{"wake-mode", func(_ *Policy, _ *Observation, e *Evidence) { e.QualifiedMode = Poweroff }},
		{"clock", func(_ *Policy, _ *Observation, e *Evidence) { e.ClockSynced = false }},
		{"backend", func(_ *Policy, _ *Observation, e *Evidence) { e.BackendQuiet = false }},
		{"pool", func(_ *Policy, _ *Observation, e *Evidence) { e.StorageSafe = false }},
		{"self-backup", func(_ *Policy, _ *Observation, e *Evidence) { e.StateBackupDurable = false }},
		{"inhibitors", func(_ *Policy, _ *Observation, e *Evidence) { e.NoInhibitors = false }},
		{"external-wake", func(_ *Policy, _ *Observation, e *Evidence) { e.ExternalWakeReady = false }},
		{"idle-short", func(_ *Policy, _ *Observation, e *Evidence) { e.IdleSince = e.IdleSince.Add(time.Nanosecond) }},
		{"idle-future", func(_ *Policy, _ *Observation, e *Evidence) { e.IdleSince = e.CapturedAt.Add(time.Hour) }},
		{"bad-count", func(_ *Policy, o *Observation, _ *Evidence) { o.Queued = -1 }},
		{"bad-limit", func(p *Policy, _ *Observation, _ *Evidence) { p.MaximumOffline = 25 * time.Hour }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			now, p, o, e := ready()
			tc.change(&p, &o, &e)
			v := Evaluate(now, p, o, e)
			if v.Candidate || v.CanExecute || len(v.Blockers) == 0 {
				t.Fatal("unsafe candidate", v)
			}
		})
	}
}
func TestPoweroffNeedsSeparateQualificationAndUnlock(t *testing.T) {
	now, p, o, e := ready()
	p.Mode = Poweroff
	if Evaluate(now, p, o, e).Candidate {
		t.Fatal("suspend qualification reused for poweroff")
	}
	e.QualifiedMode = Poweroff
	if Evaluate(now, p, o, e).Candidate {
		t.Fatal("poweroff without unattended unlock")
	}
	e.UnattendedUnlock = true
	v := Evaluate(now, p, o, e)
	if !v.Candidate || v.CanExecute {
		t.Fatal("qualified preview semantics lost", v)
	}
}

func TestDeferredPoolWorkNeedsDeadlineAndMissedWindowBlocks(t *testing.T) {
	now, p, o, e := ready()
	work := now.Add(2 * time.Hour)
	o.DeferredQueued = 3
	o.NextWorkAt = &work
	if v := Evaluate(now, p, o, e); !v.Candidate || v.CanExecute {
		t.Fatal("future pool window", v)
	}
	o.MissedPoolWindows = 1
	if v := Evaluate(now, p, o, e); v.Candidate || !slices.Contains(v.Blockers, "pool-window-missed") {
		t.Fatal("missed window hidden", v)
	}
	o.MissedPoolWindows = 0
	o.NextWorkAt = nil
	if v := Evaluate(now, p, o, e); v.Candidate || !slices.Contains(v.Blockers, "pool-window-unknown") {
		t.Fatal("unbounded pool sleep", v)
	}
}
