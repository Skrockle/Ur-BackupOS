package state

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"time"
	_ "time/tzdata"
)

const maxSchedules = 64

type Schedule struct {
	ID       string
	PolicyID string
	Zone     string
	Hour     int
	Minute   int
}

func (s Schedule) location() (*time.Location, error) {
	if !validID(s.ID) || !validID(s.PolicyID) || s.Hour < 0 || s.Hour > 23 || s.Minute < 0 || s.Minute > 59 || s.Zone == "" || len(s.Zone) > 128 || s.Zone == "Local" || strings.Contains(s.Zone, "..") || strings.HasPrefix(s.Zone, "/") {
		return nil, errors.New("invalid daily schedule")
	}
	for _, c := range s.Zone {
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '/' || c == '_' || c == '-' || c == '+') {
			return nil, errors.New("invalid time zone")
		}
	}
	loc, err := time.LoadLocation(s.Zone)
	if err != nil {
		return nil, errors.New("unknown time zone")
	}
	return loc, nil
}

// Only immutable calendar resolution is memoized. Admission, load, membership,
// watermark and claims are always read afresh in their state transaction.
var calendarCache = struct {
	sync.Mutex
	values map[calendarKey]time.Time
}{values: map[calendarKey]time.Time{}}

type calendarKey struct {
	Zone, Day    string
	Hour, Minute int
}

// DueOn enumerates actual UTC minutes, avoiding time.Date's unspecified choice
// within repeated/nonexistent local times. The scan is fixed at 54 hours.
func (s Schedule) DueOn(date string) (time.Time, error) {
	loc, err := s.location()
	if err != nil {
		return time.Time{}, err
	}
	day, err := time.Parse("2006-01-02", date)
	if err != nil || day.Format("2006-01-02") != date || !validTime(day) {
		return time.Time{}, errors.New("invalid schedule day")
	}
	key := calendarKey{s.Zone, date, s.Hour, s.Minute}
	calendarCache.Lock()
	defer calendarCache.Unlock()
	if cached, ok := calendarCache.values[key]; ok {
		return cached, nil
	}
	var best time.Time
	bestMinute := 24 * 60
	for candidate := day.Add(-15 * time.Hour); candidate.Before(day.Add(39 * time.Hour)); candidate = candidate.Add(time.Minute) {
		local := candidate.In(loc)
		if local.Format("2006-01-02") != date {
			continue
		}
		minute := local.Hour()*60 + local.Minute()
		if minute >= s.Hour*60+s.Minute && minute < bestMinute {
			best = candidate
			bestMinute = minute
		}
	}
	if best.IsZero() {
		return time.Time{}, errors.New("calendar day has no eligible local minute")
	}
	if len(calendarCache.values) >= 512 {
		clear(calendarCache.values)
	}
	calendarCache.values[key] = best
	return best, nil
}

func (s *Store) CreateSchedule(ctx context.Context, v Schedule) error {
	if _, err := v.location(); err != nil {
		return err
	}
	return s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error { return insertScheduleTx(ctx, tx, v) })
}
func insertScheduleTx(ctx context.Context, tx *sql.Tx, v Schedule) error {
	if _, err := v.location(); err != nil {
		return err
	}
	var count int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM schedules").Scan(&count); err != nil || count >= maxSchedules {
		return errors.New("schedule capacity reached")
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO schedules(id,policy_id,zone,hour,minute) VALUES(?,?,?,?,?)", v.ID, v.PolicyID, v.Zone, v.Hour, v.Minute); err != nil {
		return errors.New("schedule insertion rejected")
	}
	return nil
}

// Schedules exposes bounded read-only public planning metadata, never watermarks.
func (s *Store) Schedules(ctx context.Context) ([]Schedule, error) {
	var out []Schedule
	err := s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		all, err := readSchedules(ctx, tx)
		for _, v := range all {
			out = append(out, v.Schedule)
		}
		return err
	})
	return out, err
}

type savedSchedule struct {
	Schedule
	last string
}

func readSchedules(ctx context.Context, db schemaReader) ([]savedSchedule, error) {
	rows, err := db.QueryContext(ctx, "SELECT id,policy_id,zone,hour,minute,last_date FROM schedules ORDER BY id LIMIT 65")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []savedSchedule
	for rows.Next() {
		var v savedSchedule
		if err = rows.Scan(&v.ID, &v.PolicyID, &v.Zone, &v.Hour, &v.Minute, &v.last); err != nil {
			return nil, err
		}
		if _, err = v.location(); err != nil {
			return nil, err
		}
		if v.last != "" {
			d, e := time.Parse("2006-01-02", v.last)
			if e != nil || d.Format("2006-01-02") != v.last || !validTime(d) {
				return nil, errors.New("invalid schedule watermark")
			}
		}
		result = append(result, v)
	}
	if len(result) > maxSchedules {
		return nil, errors.New("schedule capacity exceeded")
	}
	return result, rows.Err()
}
func validateSchedules(ctx context.Context, db schemaReader) error {
	_, err := readSchedules(ctx, db)
	return err
}

// PlanDue atomically enqueues at most one latest-due day per schedule and saves
// its local calendar watermark. Clock rollback cannot lower this watermark.
func (s *Store) PlanDue(ctx context.Context, now time.Time) error {
	if !validTime(now) {
		return errors.New("invalid planning clock")
	}
	return s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		schedules, err := readSchedules(ctx, tx)
		if err != nil {
			return err
		}

		pools, err := readPools(ctx, tx)
		if err != nil {
			return err
		}
		if err = planPools(ctx, tx, now, pools); err != nil {
			return err
		}
		membership := poolMembership(pools)
		for _, v := range schedules {
			if membership[v.PolicyID] {
				continue
			}
			candidate, _ := latestScheduledDay(v, now)
			if candidate == "" {
				continue
			}
			digest := sha256.Sum256([]byte(v.ID + "\x00" + candidate))
			id := hex.EncodeToString(digest[:])
			if err = enqueueTx(ctx, tx, Job{ID: id, PolicyID: v.PolicyID, Kind: "backup", State: "queued"}); err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, "UPDATE schedules SET last_date=? WHERE id=?", candidate, v.ID); err != nil {
				return err
			}
		}
		return nil
	})
}

// Shared by durable admission and read-only energy planning. Never advance a
// watermark here; it belongs to the enqueue transaction only.
func latestScheduledDay(v savedSchedule, now time.Time) (string, time.Time) {
	loc, _ := v.location()
	date := now.In(loc).Format("2006-01-02")
	day, _ := time.Parse("2006-01-02", date)
	for days := 0; days < 3; days++ {
		candidate := day.AddDate(0, 0, -days).Format("2006-01-02")
		if candidate <= v.last {
			break
		}
		due, err := v.DueOn(candidate)
		if err == nil && !due.After(now) {
			return candidate, due
		}
	}
	return "", time.Time{}
}
