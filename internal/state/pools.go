package state

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"time"
	"ur-backupos/internal/access"
	"ur-backupos/internal/load"
)

const maxJobPools = 32
const maxPoolMembers = 32

type JobPool struct {
	ID, Zone                                                                                        string
	Hour, Minute, WindowMinutes, MaxParallel, CPU, Memory, IOPressure, NetworkMbps, StartGapSeconds int
	PolicyIDs                                                                                       []string
	lastDate                                                                                        string
	lastStart                                                                                       int64
}
type PoolWindow struct {
	Day        string
	Start, End time.Time
	Open       bool
}

func (p JobPool) Limits() load.Limits {
	return load.Limits{CPU: p.CPU, Memory: p.Memory, IOPressure: p.IOPressure, NetworkMbps: p.NetworkMbps}
}
func (p JobPool) valid() bool {
	_, err := (Schedule{ID: p.ID, PolicyID: p.ID, Zone: p.Zone, Hour: p.Hour, Minute: p.Minute}).location()
	if err != nil || p.WindowMinutes < 1 || p.WindowMinutes > 720 || p.MaxParallel < 1 || p.MaxParallel > 8 || p.StartGapSeconds < 5 || p.StartGapSeconds > 300 || !p.Limits().Valid() || len(p.PolicyIDs) < 1 || len(p.PolicyIDs) > maxPoolMembers {
		return false
	}
	seen := map[string]bool{}
	for _, id := range p.PolicyIDs {
		if !validID(id) || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

// Window returns the current open window, otherwise the next future one.
// Durations are elapsed minutes; the common scheduler resolves local DST starts.
func (p JobPool) Window(now time.Time) (PoolWindow, error) {
	if !validTime(now) || !p.valid() {
		return PoolWindow{}, errors.New("invalid pool window")
	}
	schedule := Schedule{ID: p.ID, PolicyID: p.ID, Zone: p.Zone, Hour: p.Hour, Minute: p.Minute}
	loc, _ := schedule.location()
	day, _ := time.Parse("2006-01-02", now.In(loc).Format("2006-01-02"))
	var next PoolWindow
	for offset := -1; offset < 3; offset++ {
		date := day.AddDate(0, 0, offset).Format("2006-01-02")
		start, err := schedule.DueOn(date)
		if err != nil {
			continue
		}
		end := start.Add(time.Duration(p.WindowMinutes) * time.Minute)
		if !validTime(end) {
			continue
		}
		w := PoolWindow{Day: date, Start: start, End: end, Open: !now.Before(start) && now.Before(end)}
		if w.Open {
			return w, nil
		}
		if start.After(now) && (next.Start.IsZero() || start.Before(next.Start)) {
			next = w
		}
	}
	if next.Start.IsZero() {
		return next, errors.New("pool window unavailable")
	}
	return next, nil
}
func readPools(ctx context.Context, db schemaReader) ([]JobPool, error) {
	rows, err := db.QueryContext(ctx, "SELECT id,zone,hour,minute,window_minutes,max_parallel,cpu_limit,memory_limit,io_limit,network_mbps,start_gap,last_date,last_start FROM job_pools ORDER BY id LIMIT 33")
	if err != nil {
		return nil, err
	}
	var pools []JobPool
	for rows.Next() {
		var p JobPool
		if err = rows.Scan(&p.ID, &p.Zone, &p.Hour, &p.Minute, &p.WindowMinutes, &p.MaxParallel, &p.CPU, &p.Memory, &p.IOPressure, &p.NetworkMbps, &p.StartGapSeconds, &p.lastDate, &p.lastStart); err != nil {
			break
		}
		pools = append(pools, p)
	}
	endErr := rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	if endErr != nil || len(pools) > maxJobPools {
		return nil, errors.New("invalid pool inventory")
	}
	for i := range pools {
		p := &pools[i]
		members, e := db.QueryContext(ctx, "SELECT policy_id FROM pool_members WHERE pool_id=? ORDER BY policy_id LIMIT 33", p.ID)
		if e != nil {
			return nil, e
		}
		for members.Next() {
			var id string
			if err = members.Scan(&id); err != nil {
				break
			}
			p.PolicyIDs = append(p.PolicyIDs, id)
		}
		e = members.Err()
		members.Close()
		if err != nil || e != nil || !p.valid() {
			return nil, errors.New("invalid pool metadata")
		}
		if p.lastDate != "" {
			day, e := time.Parse("2006-01-02", p.lastDate)
			if e != nil || day.Format("2006-01-02") != p.lastDate || !validTime(day) {
				return nil, errors.New("invalid pool watermark")
			}
		}
	}
	return pools, nil
}
func validatePools(ctx context.Context, db schemaReader) error {
	pools, err := readPools(ctx, db)
	if err != nil {
		return err
	}
	rows, err := db.QueryContext(ctx, "SELECT pool_id,day,opens,closes FROM pool_runs LIMIT 4097")
	if err != nil {
		return err
	}
	count := 0
	for rows.Next() {
		var id, day string
		var opens, closes int64
		if err = rows.Scan(&id, &day, &opens, &closes); err != nil {
			break
		}
		count++
		found := false
		for _, p := range pools {
			if p.ID == id {
				start, e := (Schedule{ID: p.ID, PolicyID: p.ID, Zone: p.Zone, Hour: p.Hour, Minute: p.Minute}).DueOn(day)
				if e == nil && start.UnixNano() == opens && start.Add(time.Duration(p.WindowMinutes)*time.Minute).UnixNano() == closes {
					found = true
				}
			}
		}
		if !found {
			err = errors.New("invalid pool run window")
			break
		}
	}
	endErr := rows.Err()
	rows.Close()
	if err != nil || endErr != nil || count > maxObjects {
		return errors.New("invalid pool run inventory")
	}
	var n int
	for _, q := range []string{
		"SELECT count(*) FROM pool_jobs pj JOIN jobs j ON j.id=pj.job_id JOIN job_runs r ON r.job_id=j.id LEFT JOIN pool_members m ON m.policy_id=j.policy_id AND m.pool_id=pj.pool_id WHERE m.policy_id IS NULL OR r.kind!='backup'",
		"SELECT count(*) FROM jobs j JOIN job_runs r ON r.job_id=j.id JOIN pool_members m ON m.policy_id=j.policy_id LEFT JOIN pool_jobs pj ON pj.job_id=j.id WHERE r.kind='backup' AND r.state IN ('queued','running','reconciling') AND pj.job_id IS NULL",
	} {
		if err := db.QueryRowContext(ctx, q).Scan(&n); err != nil || n != 0 {
			return errors.New("invalid pool job linkage")
		}
	}
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM pool_runs").Scan(&n); err != nil || n > maxObjects {
		return errors.New("pool run capacity exceeded")
	}
	return nil
}
func (s *Store) JobPools(ctx context.Context) ([]JobPool, error) {
	var out []JobPool
	err := s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error { var e error; out, e = readPools(ctx, tx); return e })
	return out, err
}
func (s *Store) CreateJobPool(ctx context.Context, c VaultCaller, p JobPool) error {
	return s.createJobPoolAt(ctx, c, p, time.Now().UTC())
}
func (s *Store) createJobPoolAt(ctx context.Context, c VaultCaller, p JobPool, now time.Time) error {
	if !p.valid() || !validTime(now) {
		return errors.New("invalid pool metadata")
	}
	return s.vaultOperationGuarded(ctx, c, "configuration.pool-created", p.ID, func(ctx context.Context, tx *sql.Tx) error {
		var pending int
		if tx.QueryRowContext(ctx, "SELECT coalesce(max(recovery_pending),0) FROM vault_config").Scan(&pending) != nil || pending != 0 {
			return errVault
		}
		return nil
	}, func(ctx context.Context, tx *sql.Tx, actor access.Principal) error {
		if !actor.Allows(access.ManageConfiguration, access.Scope{}) {
			return errVault
		}
		var count int
		if tx.QueryRowContext(ctx, "SELECT count(*) FROM job_pools").Scan(&count) != nil || count >= maxJobPools {
			return errors.New("pool capacity reached")
		}
		for _, id := range p.PolicyIDs {
			if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM job_runs r JOIN jobs j ON j.id=r.job_id WHERE j.policy_id=? AND r.kind='backup' AND (r.state IN ('running','reconciling') OR (r.state='queued' AND (r.attempt>0 OR r.execution_id!='')))", id).Scan(&count); err != nil || count != 0 {
				return errors.New("pool member has unresolved execution")
			}
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO job_pools(id,zone,hour,minute,window_minutes,max_parallel,cpu_limit,memory_limit,io_limit,network_mbps,start_gap) VALUES(?,?,?,?,?,?,?,?,?,?,?)", p.ID, p.Zone, p.Hour, p.Minute, p.WindowMinutes, p.MaxParallel, p.CPU, p.Memory, p.IOPressure, p.NetworkMbps, p.StartGapSeconds); err != nil {
			return err
		}
		for _, id := range p.PolicyIDs {
			if _, err := tx.ExecContext(ctx, "INSERT INTO pool_members(policy_id,pool_id) VALUES(?,?)", id, p.ID); err != nil {
				return err
			}
		}
		w, err := p.Window(now)
		if err != nil {
			return err
		}
		firstDay, _ := time.Parse("2006-01-02", w.Day)
		if !validTime(firstDay.AddDate(0, 0, -1)) {
			return errors.New("pool calendar boundary unavailable")
		}
		if _, err = tx.ExecContext(ctx, "UPDATE job_pools SET last_date=? WHERE id=?", firstDay.AddDate(0, 0, -1).Format("2006-01-02"), p.ID); err != nil {
			return err
		}
		if err = ensurePoolRun(ctx, tx, p, w); err != nil {
			return err
		}
		// Only never-started queued backups can be reassigned to this explicit window.
		for _, id := range p.PolicyIDs {
			if _, err = tx.ExecContext(ctx, "INSERT INTO pool_jobs(job_id,pool_id,day) SELECT r.job_id,?,? FROM job_runs r JOIN jobs j ON j.id=r.job_id WHERE j.policy_id=? AND r.kind='backup' AND r.state='queued' AND r.attempt=0 AND r.execution_id=''", p.ID, w.Day, id); err != nil {
				return err
			}
		}
		return nil
	})
}
func ensurePoolRun(ctx context.Context, tx *sql.Tx, p JobPool, w PoolWindow) error {
	var count int
	if tx.QueryRowContext(ctx, "SELECT count(*) FROM pool_runs WHERE pool_id=? AND day=?", p.ID, w.Day).Scan(&count) != nil {
		return errors.New("read pool run")
	}
	if count != 0 {
		return nil
	}
	if tx.QueryRowContext(ctx, "SELECT count(*) FROM pool_runs").Scan(&count) != nil || count >= maxObjects {
		return errors.New("pool run quota reached")
	}
	_, err := tx.ExecContext(ctx, "INSERT INTO pool_runs(pool_id,day,opens,closes) VALUES(?,?,?,?)", p.ID, w.Day, w.Start.UnixNano(), w.End.UnixNano())
	return err
}
func planPools(ctx context.Context, tx *sql.Tx, now time.Time, pools []JobPool) error {
	for _, p := range pools {
		day, start := latestScheduledDay(savedSchedule{Schedule: Schedule{ID: p.ID, PolicyID: p.ID, Zone: p.Zone, Hour: p.Hour, Minute: p.Minute}, last: p.lastDate}, now)
		if start.IsZero() {
			continue
		}
		w := PoolWindow{Day: day, Start: start, End: start.Add(time.Duration(p.WindowMinutes) * time.Minute)}
		var err error
		if err = ensurePoolRun(ctx, tx, p, w); err != nil {
			return err
		}
		for _, policy := range p.PolicyIDs {
			var pending int
			if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM pool_jobs pj JOIN jobs j ON j.id=pj.job_id JOIN job_runs r ON r.job_id=j.id WHERE j.policy_id=? AND r.state IN ('queued','running','reconciling')", policy).Scan(&pending); err != nil {
				return err
			}
			if pending > 0 {
				continue
			}
			sum := sha256.Sum256([]byte("pool\x00" + p.ID + "\x00" + w.Day + "\x00" + policy))
			id := hex.EncodeToString(sum[:])
			if err = enqueueTx(ctx, tx, Job{ID: id, PolicyID: policy, Kind: "backup", State: "queued"}); err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, "INSERT OR IGNORE INTO pool_jobs(job_id,pool_id,day) VALUES(?,?,?)", id, p.ID, w.Day); err != nil {
				return err
			}
		}
		if _, err = tx.ExecContext(ctx, "UPDATE job_pools SET last_date=? WHERE id=?", w.Day, p.ID); err != nil {
			return err
		}
	}
	return nil
}
func poolForJob(ctx context.Context, tx *sql.Tx, id string) (*JobPool, error) {
	pools, err := readPools(ctx, tx)
	if err != nil {
		return nil, err
	}
	return poolForJobFrom(ctx, tx, id, pools)
}
func poolForJobFrom(ctx context.Context, tx *sql.Tx, id string, pools []JobPool) (*JobPool, error) {
	var policy, kind string
	if err := tx.QueryRowContext(ctx, "SELECT j.policy_id,r.kind FROM jobs j JOIN job_runs r ON r.job_id=j.id WHERE j.id=?", id).Scan(&policy, &kind); err != nil {
		return nil, err
	}
	if kind != "backup" {
		return nil, nil
	}
	for i := range pools {
		p := &pools[i]
		for _, member := range p.PolicyIDs {
			if member != policy {
				continue
			}
			var linked string
			if err := tx.QueryRowContext(ctx, "SELECT pool_id FROM pool_jobs WHERE job_id=?", id).Scan(&linked); err != nil || linked != p.ID {
				return nil, errors.New("pool job linkage unavailable")
			}
			return p, nil
		}
	}
	return nil, nil
}
func poolAdmission(ctx context.Context, tx *sql.Tx, c Claim, now time.Time, sample load.Sample, pools []JobPool) (time.Time, bool, error) {
	p, err := poolForJobFrom(ctx, tx, c.ID, pools)
	if err != nil || p == nil {
		return time.Time{}, p == nil && err == nil, err
	}
	w, err := p.Window(now)
	if err != nil {
		return time.Time{}, false, err
	}
	if !w.Open || w.Day < p.lastDate || !sample.Allows(now, p.Limits()) {
		return time.Time{}, false, nil
	}
	// This persisted limit counts uncertain executions too, including expired leases.
	var active int
	if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM pool_jobs pj JOIN job_runs r ON r.job_id=pj.job_id WHERE pj.pool_id=? AND r.state IN ('running','reconciling')", p.ID).Scan(&active); err != nil {
		return time.Time{}, false, err
	}
	var last int64
	if err = tx.QueryRowContext(ctx, "SELECT coalesce(max(last_start),0) FROM job_pools").Scan(&last); err != nil {
		return time.Time{}, false, err
	}
	if active >= p.MaxParallel || now.UnixNano() < p.lastStart || now.UnixNano()-p.lastStart < int64(time.Duration(p.StartGapSeconds)*time.Second) || now.UnixNano() < last || now.UnixNano()-last < int64(5*time.Second) {
		return time.Time{}, false, nil
	}
	return w.End, true, nil
}
func poolMembership(pools []JobPool) map[string]bool {
	out := map[string]bool{}
	for _, p := range pools {
		for _, id := range p.PolicyIDs {
			out[id] = true
		}
	}
	return out
}

func attachPoolJob(ctx context.Context, tx *sql.Tx, j Job, now time.Time) error {
	if j.Kind != "backup" {
		return nil
	}
	var id string
	err := tx.QueryRowContext(ctx, "SELECT pool_id FROM pool_members WHERE policy_id=?", j.PolicyID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var count int
	if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM pool_jobs WHERE job_id=?", j.ID).Scan(&count); err != nil || count > 0 {
		return err
	}
	pools, err := readPools(ctx, tx)
	if err != nil {
		return err
	}
	for _, p := range pools {
		if p.ID == id {
			w, err := p.Window(now)
			if err != nil {
				return err
			}
			if err = ensurePoolRun(ctx, tx, p, w); err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, "INSERT INTO pool_jobs(job_id,pool_id,day) VALUES(?,?,?)", j.ID, p.ID, w.Day)
			return err
		}
	}
	return errors.New("job pool unavailable")
}

// ExecutionPermitted is an INTERNAL adapter launch check after native absence
// inspection. It grants no new claim and never revives an expired claim.
func (s *Store) ExecutionPermitted(ctx context.Context, c Claim, now time.Time, sample load.Sample) (bool, error) {
	allowed := false
	err := s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		current, err := s.checkedClaim(ctx, tx, c, now)
		if err != nil {
			return err
		}
		if current.Reconciling || (!current.StartBefore.IsZero() && !now.Before(current.StartBefore)) {
			return nil
		}
		p, err := poolForJob(ctx, tx, c.ID)
		if err != nil {
			return err
		}
		if p == nil {
			allowed = true
			return nil
		}
		w, err := p.Window(now)
		if err != nil {
			return err
		}
		allowed = w.Open && w.Day >= p.lastDate && sample.Allows(now, p.Limits())
		return nil
	})
	return allowed, err
}

// DeferUnstarted requires a fresh live claim and a trusted native proof of
// absence+quiescence. It cannot discard an attempt which actually executed.
func (s *Store) DeferUnstarted(ctx context.Context, c Claim, now time.Time, o Outcome) error {
	if !validTime(now) || c.Reconciling || o.Status != Absent || !o.Quiescent || o.JobID != c.ID || o.ExecutionID != c.ExecutionID {
		return errors.New("unstarted proof required")
	}
	return s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		current, err := s.checkedClaim(ctx, tx, c, now)
		if err != nil {
			return err
		}
		if current.Reconciling || current.Reference != "" || current.Attempt < 1 {
			return errors.New("execution cannot be deferred")
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM job_locks WHERE job_id=? AND execution_id=?", c.ID, c.ExecutionID); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "UPDATE job_runs SET state='queued',attempt=attempt-1,execution_id='',claim_token='',owner_epoch='',lease_until=0,next_run=? WHERE job_id=?", now.Add(5*time.Second).UnixNano(), c.ID)
		if err == nil {
			err = deleteAdmission(ctx, tx, current)
		}
		return err
	})
}

// JobPoolStatus exposes bounded public counts; callers must authorize global access.
type JobPoolStatus struct{ Queued, Active, Missed int }

func (s *Store) JobPoolStatus(ctx context.Context, id string, now time.Time) (JobPoolStatus, error) {
	var out JobPoolStatus
	if !validID(id) || !validTime(now) {
		return out, errors.New("invalid pool status")
	}
	err := s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, "SELECT coalesce(sum(r.state='queued'),0),coalesce(sum(r.state IN ('running','reconciling')),0),count(DISTINCT CASE WHEN r.state='queued' AND pr.closes<=? THEN pj.day END) FROM pool_jobs pj JOIN job_runs r ON r.job_id=pj.job_id JOIN pool_runs pr ON pr.pool_id=pj.pool_id AND pr.day=pj.day WHERE pj.pool_id=?", now.UnixNano(), id).Scan(&out.Queued, &out.Active, &out.Missed)
	})
	return out, err
}
