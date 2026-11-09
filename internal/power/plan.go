// Package power plans bounded offline windows. A preview is NEVER permission
// to transition a host: atomic admission, wake readback and a qualified helper
// are separate obligations, not implemented by this package.
package power

import "time"

type Mode string

const (
	Disabled Mode = "disabled"
	Suspend  Mode = "suspend"
	Poweroff Mode = "poweroff"
)

type Policy struct {
	Mode           Mode          `json:"mode"`
	IdleFor        time.Duration `json:"-"`
	MinimumSleep   time.Duration `json:"-"`
	WakeLead       time.Duration `json:"-"`
	MaximumOffline time.Duration `json:"-"`
}

func Defaults(mode Mode) Policy {
	return Policy{mode, 10 * time.Minute, 15 * time.Minute, 10 * time.Minute, 6 * time.Hour}
}

// Observation comes from one trusted state transaction, never request claims.
// No job identifiers, tokens or key references are necessary for planning.
type Observation struct {
	CapturedAt                                          time.Time  `json:"captured_at"`
	NextWorkAt                                          *time.Time `json:"next_work_at,omitempty"`
	Queued, Active, Reconciling, Failed, Locks          int
	DeferredQueued, MissedPoolWindows                   int
	RecoveryPending, AuditPending, ScheduleClockInvalid bool
}

// Evidence is an INTERNAL future host-coordinator contract. Zero means unknown,
// not healthy. The current CLI supplies no unqualified positive host claims.
type Evidence struct {
	CapturedAt, IdleSince                                      time.Time
	QualifiedMode                                              Mode
	ClockSynced, BackendQuiet, StorageSafe, StateBackupDurable bool
	UnattendedUnlock, ExternalWakeReady, NoInhibitors          bool
}

// Admission holds the store-owned sleep facts confirmed in one bounded flow:
// audit durability and a fresh independently verified state backup. Host
// evidence remains the separate qualified helper's obligation. This is an
// observation, never permission to transition the host.
type Admission struct {
	CapturedAt         time.Time `json:"captured_at"`
	AuditDurable       bool      `json:"audit_durable"`
	StateBackupDurable bool      `json:"state_backup_durable"`
}
type Preview struct {
	Mode       Mode       `json:"mode"`
	ReadOnly   bool       `json:"read_only"`
	CanExecute bool       `json:"can_execute"`
	Candidate  bool       `json:"candidate"`
	WakeAt     *time.Time `json:"wake_at,omitempty"`
	WorkAt     *time.Time `json:"next_work_at,omitempty"`
	Blockers   []string   `json:"blockers"`
}

func validTime(t time.Time) bool {
	return !t.Before(time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)) && t.Before(time.Date(2200, 1, 1, 0, 0, 0, 0, time.UTC))
}
func fresh(now, at time.Time) bool {
	wall := now.UTC().Sub(at.UTC())
	return validTime(at) && !at.After(now) && now.Sub(at) <= 5*time.Second && wall >= 0 && wall <= 5*time.Second
}
func Evaluate(now time.Time, p Policy, o Observation, e Evidence) Preview {
	result := Preview{Mode: p.Mode, ReadOnly: true, Blockers: []string{}}
	block := func(reason string) { result.Blockers = append(result.Blockers, reason) }
	if !validTime(now) || (p.Mode != Disabled && p.Mode != Suspend && p.Mode != Poweroff) || p.IdleFor < time.Minute || p.IdleFor > 24*time.Hour || p.MinimumSleep < time.Minute || p.MinimumSleep > 24*time.Hour || p.WakeLead < time.Minute || p.WakeLead > 2*time.Hour || p.MaximumOffline > 24*time.Hour || p.MaximumOffline < p.WakeLead+p.MinimumSleep {
		block("policy-or-clock-invalid")
		return result
	}
	if p.Mode == Disabled {
		block("policy-disabled")
		return result
	}
	if !fresh(now, o.CapturedAt) {
		block("state-observation-stale")
	}
	if o.DeferredQueued < 0 || o.MissedPoolWindows < 0 || o.Queued < 0 || o.Active < 0 || o.Reconciling < 0 || o.Failed < 0 || o.Locks < 0 {
		block("state-observation-invalid")
	}
	if o.MissedPoolWindows > 0 {
		block("pool-window-missed")
	}
	if o.DeferredQueued > 0 && o.NextWorkAt == nil {
		block("pool-window-unknown")
	}
	if o.Queued > 0 {
		block("queued-work")
	}
	if o.Active > 0 || o.Reconciling > 0 {
		block("execution-unresolved")
	}
	if o.Failed > 0 {
		block("failed-work-unreviewed")
	}
	if o.Locks > 0 {
		block("resource-locks-held")
	}
	if o.RecoveryPending {
		block("recovery-pending")
	}
	if o.AuditPending {
		block("audit-not-durable")
	}
	if o.ScheduleClockInvalid {
		block("schedule-clock-inconsistent")
	}
	if !fresh(now, e.CapturedAt) {
		block("host-observation-stale")
	}
	if e.QualifiedMode != p.Mode {
		block("wake-unqualified")
	}
	if !e.ClockSynced {
		block("clock-unsynchronized")
	}
	if !e.BackendQuiet {
		block("backend-quiescence-unconfirmed")
	}
	if !e.StorageSafe {
		block("storage-not-confirmed-safe")
	}
	if !e.StateBackupDurable {
		block("state-backup-unconfirmed")
	}
	if !e.NoInhibitors {
		block("inhibitors-unconfirmed")
	}
	if !e.ExternalWakeReady {
		block("external-wake-unconfirmed")
	}
	if p.Mode == Poweroff && !e.UnattendedUnlock {
		block("unattended-unlock-unconfirmed")
	}
	if !validTime(e.IdleSince) || e.IdleSince.After(now) || now.Sub(e.IdleSince) < p.IdleFor || now.UTC().Sub(e.IdleSince.UTC()) < p.IdleFor {
		block("idle-window-unconfirmed")
	}
	wake := now.Add(p.MaximumOffline)
	if !validTime(wake) {
		block("wake-window-invalid")
		return result
	}
	if o.NextWorkAt != nil {
		work := o.NextWorkAt.UTC()
		result.WorkAt = &work
		if !validTime(work) {
			block("work-deadline-invalid")
			return result
		}
		if !work.After(now) {
			block("work-due")
		}
		if target := work.Add(-p.WakeLead); target.Before(wake) {
			wake = target
		}
	}
	if wake.Sub(now) < p.MinimumSleep {
		block("offline-window-too-short")
	} else {
		wake = wake.UTC()
		result.WakeAt = &wake
	}
	result.Candidate = len(result.Blockers) == 0
	// Even a candidate needs a fresh admission reservation, verified alarm,
	// recheck and native helper. This value is intentionally always false.
	return result
}
