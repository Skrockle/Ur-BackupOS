package state

import (
	"context"
	"database/sql"
	"errors"
	"time"
	"ur-backupos/internal/power"
)

// auditDurability is one consistent read of the external audit copy state.
// Durable means the witness requirement is active and every local event is
// archived through a confirmed receipt with no pending publication.
func auditDurability(ctx context.Context, tx schemaReader) (bool, error) {
	audit, err := auditInfo(ctx, tx)
	if err != nil {
		return false, err
	}
	var vault, identity int64
	if err = tx.QueryRowContext(ctx, "SELECT coalesce(max(seq),0) FROM vault_events").Scan(&vault); err != nil {
		return false, err
	}
	if err = tx.QueryRowContext(ctx, "SELECT coalesce(max(seq),0) FROM identity_events").Scan(&identity); err != nil {
		return false, err
	}
	var pending int
	if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM audit_pending").Scan(&pending); err != nil {
		return false, err
	}
	return audit.WitnessRequired && pending == 0 && vault <= audit.VaultArchived && identity <= audit.IdentityArchived, nil
}

// PowerAdmission confirms the two store-owned sleep facts in one bounded,
// explicit flow: confirmed audit durability and a fresh independently verified
// state backup into an explicitly new isolated directory. Host evidence (idle,
// clock, backend quiescence, inhibitors, wake) remains the separate qualified
// helper's obligation. The result is an admission observation, never a
// permission to transition the host.
func (s *Store) PowerAdmission(ctx context.Context, sink AuditSink, destination string, now time.Time) (power.Admission, error) {
	out := power.Admission{CapturedAt: now.UTC()}
	if !validTime(now) {
		return out, errors.New("invalid admission clock")
	}
	if sink != nil {
		if err := s.PublishAudit(ctx, sink); err != nil {
			return out, errors.New("audit publication not confirmed")
		}
	}
	err := s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		durable, e := auditDurability(ctx, tx)
		out.AuditDurable = durable
		return e
	})
	if err != nil {
		return out, errors.New("audit admission unavailable")
	}
	if err = s.Backup(ctx, destination); err != nil {
		return out, errors.New("state backup admission unavailable")
	}
	out.StateBackupDurable = true
	return out, nil
}

// PowerObservation is one consistent read transaction, NOT a reservation. A
// caller must never use it as proof that new work cannot arrive afterwards.
func (s *Store) PowerObservation(ctx context.Context, now time.Time) (power.Observation, error) {
	o := power.Observation{}
	if !validTime(now) {
		return o, errors.New("invalid planning clock")
	}
	err := s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, `SELECT coalesce(sum(state='queued'),0),coalesce(sum(state='running'),0),coalesce(sum(state='reconciling'),0),coalesce(sum(state='failed'),0) FROM job_runs`).Scan(&o.Queued, &o.Active, &o.Reconciling, &o.Failed); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM job_locks").Scan(&o.Locks); err != nil {
			return err
		}
		var pending int
		if err := tx.QueryRowContext(ctx, "SELECT coalesce(max(recovery_pending),0) FROM vault_config").Scan(&pending); err != nil {
			return err
		}
		o.RecoveryPending = pending != 0
		durable, err := auditDurability(ctx, tx)
		if err != nil {
			return err
		}
		o.AuditPending = !durable
		earlier := func(t time.Time) {
			if o.NextWorkAt == nil || t.Before(*o.NextWorkAt) {
				t = t.UTC()
				o.NextWorkAt = &t
			}
		}
		var retry sql.NullInt64
		if err = tx.QueryRowContext(ctx, "SELECT min(r.next_run) FROM job_runs r LEFT JOIN pool_jobs pj ON pj.job_id=r.job_id WHERE r.state='queued' AND pj.job_id IS NULL").Scan(&retry); err != nil {
			return err
		}
		if retry.Valid {
			if retry.Int64 <= now.UnixNano() {
				earlier(now)
			} else {
				earlier(time.Unix(0, retry.Int64))
			}
		}
		pools, err := readPools(ctx, tx)
		if err != nil {
			return err
		}
		membership := poolMembership(pools)
		for _, p := range pools {
			w, e := p.Window(now)
			if e != nil {
				return e
			}
			loc, _ := (Schedule{ID: p.ID, PolicyID: p.ID, Zone: p.Zone, Hour: p.Hour, Minute: p.Minute}).location()
			if now.In(loc).Format("2006-01-02") < p.lastDate || now.UnixNano() < p.lastStart {
				o.ScheduleClockInvalid = true
			}
			var queued, missed int
			if err = tx.QueryRowContext(ctx, "SELECT coalesce(sum(r.state='queued'),0),count(DISTINCT CASE WHEN r.state='queued' AND pr.closes<=? THEN pj.day END) FROM pool_jobs pj JOIN pool_runs pr ON pr.pool_id=pj.pool_id AND pr.day=pj.day JOIN job_runs r ON r.job_id=pj.job_id WHERE pj.pool_id=?", now.UnixNano(), p.ID).Scan(&queued, &missed); err != nil {
				return err
			}
			o.MissedPoolWindows += missed
			if !w.Open {
				o.Queued -= queued
				o.DeferredQueued += queued
			}
			schedule := savedSchedule{Schedule: Schedule{ID: p.ID, PolicyID: p.ID, Zone: p.Zone, Hour: p.Hour, Minute: p.Minute}, last: p.lastDate}
			_, due := latestScheduledDay(schedule, now)
			if !due.IsZero() {
				earlier(due)
				if !now.Before(due.Add(time.Duration(p.WindowMinutes) * time.Minute)) {
					o.MissedPoolWindows++
				}
			} else if w.Open && queued == 0 {
				next, e := p.Window(w.End)
				if e != nil {
					return e
				}
				earlier(next.Start)
			} else {
				earlier(w.Start)
			}
		}
		schedules, err := readSchedules(ctx, tx)
		if err != nil {
			return err
		}
		for _, v := range schedules {
			if membership[v.PolicyID] {
				continue
			}
			loc, _ := v.location()
			day, _ := time.Parse("2006-01-02", now.In(loc).Format("2006-01-02"))
			if v.last > day.Format("2006-01-02") {
				o.ScheduleClockInvalid = true
				continue
			}
			if _, due := latestScheduledDay(v, now); !due.IsZero() {
				earlier(due)
				continue
			}
			found := false
			for offset := 0; offset < 3; offset++ {
				date := day.AddDate(0, 0, offset).Format("2006-01-02")
				if date <= v.last {
					continue
				}
				due, e := v.DueOn(date)
				if e == nil && due.After(now) {
					earlier(due)
					found = true
					break
				}
			}
			if !found {
				return errors.New("next scheduled work unavailable")
			}
		}
		o.CapturedAt = now.UTC()
		return nil
	})
	if err != nil {
		return power.Observation{}, err
	}
	return o, nil
}
