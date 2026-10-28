package state

import (
	"context"
	"database/sql"
	"errors"
	"time"
	"ur-backupos/internal/power"
)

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
		audit, err := auditInfo(ctx, tx)
		if err != nil {
			return err
		}
		var vault, identity int64
		if err = tx.QueryRowContext(ctx, "SELECT coalesce(max(seq),0) FROM vault_events").Scan(&vault); err != nil {
			return err
		}
		if err = tx.QueryRowContext(ctx, "SELECT coalesce(max(seq),0) FROM identity_events").Scan(&identity); err != nil {
			return err
		}
		if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM audit_pending").Scan(&pending); err != nil {
			return err
		}
		o.AuditPending = !audit.WitnessRequired || pending > 0 || vault > audit.VaultArchived || identity > audit.IdentityArchived
		earlier := func(t time.Time) {
			if o.NextWorkAt == nil || t.Before(*o.NextWorkAt) {
				t = t.UTC()
				o.NextWorkAt = &t
			}
		}
		var retry sql.NullInt64
		if err = tx.QueryRowContext(ctx, "SELECT min(next_run) FROM job_runs WHERE state='queued'").Scan(&retry); err != nil {
			return err
		}
		if retry.Valid {
			if retry.Int64 <= now.UnixNano() {
				earlier(now)
			} else {
				earlier(time.Unix(0, retry.Int64))
			}
		}
		schedules, err := readSchedules(ctx, tx)
		if err != nil {
			return err
		}
		for _, v := range schedules {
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
