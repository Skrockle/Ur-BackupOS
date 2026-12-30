package state

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// OpenJob is a job that is not finished, with the plan it belongs to. The
// caller filters by what the viewer may read.
type OpenJob struct {
	Job
	SourceID, TargetID string
	// Began is when this server gave the work out; zero if it has not yet. A
	// job never keeps running across a restart of the server, so nothing needs
	// to be stored.
	Began time.Time
}

// SystemEvent is the outcome of a change of the appliance.
type SystemEvent struct {
	At      time.Time
	Subject string
	OK      bool
}

// systemEventReach bounds how far back SystemEvents looks.
const systemEventReach = 5000

func (s *Store) noteBegin(c Claim, now time.Time) {
	s.beganMu.Lock()
	defer s.beganMu.Unlock()
	if s.began == nil {
		s.began = map[string]time.Time{}
	}
	if !c.Reconciling {
		s.began[c.ID] = now
	}
}

// OpenJobs lists the jobs that wait or run, without the finished ones that
// Snapshot reads as well: every page of the console asks for them.
func (s *Store) OpenJobs(ctx context.Context) ([]OpenJob, error) {
	var out []OpenJob
	open := map[string]bool{}
	err := s.readOnly(ctx, func(ctx context.Context, tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT j.id,j.policy_id,r.state,r.kind,coalesce(r.archive_target_id,''),p.source_id,p.target_id FROM job_runs r JOIN jobs j ON j.id=r.job_id JOIN policies p ON p.id=j.policy_id WHERE r.state IN ('queued','running','reconciling') ORDER BY r.rowid LIMIT ?", maxJobs)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var j OpenJob
			if err = rows.Scan(&j.ID, &j.PolicyID, &j.State, &j.Kind, &j.ArchiveTargetID, &j.SourceID, &j.TargetID); err != nil {
				return err
			}
			out = append(out, j)
			open[j.ID] = true
		}
		return rows.Err()
	})
	if err != nil {
		return nil, errors.New("read open jobs")
	}
	s.beganMu.Lock()
	defer s.beganMu.Unlock()
	for id := range s.began {
		if !open[id] {
			delete(s.began, id)
		}
	}
	for i := range out {
		if out[i].State == "running" {
			out[i].Began = s.began[out[i].ID]
		}
	}
	return out, nil
}

// SystemEvents lists the last outcomes of system changes whose subject starts
// with one of the prefixes, newest first. It is for the page of an
// administrator, who may read the whole ledger; reading leaves no entry.
func (s *Store) SystemEvents(ctx context.Context, prefixes []string, limit int) ([]SystemEvent, error) {
	var out []SystemEvent
	err := s.readOnly(ctx, func(ctx context.Context, tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT occurred,subject,accepted FROM vault_events WHERE seq>(SELECT coalesce(max(seq),0) FROM vault_events)-? AND action='system.completed' ORDER BY seq DESC", systemEventReach)
		if err != nil {
			return err
		}
		defer rows.Close()
		for len(out) < limit && rows.Next() {
			var e SystemEvent
			var at int64
			if err = rows.Scan(&at, &e.Subject, &e.OK); err != nil {
				return err
			}
			for _, prefix := range prefixes {
				if strings.HasPrefix(e.Subject, prefix) {
					e.At = time.Unix(at, 0).UTC()
					out = append(out, e)
					break
				}
			}
		}
		return rows.Err()
	})
	if err != nil {
		return nil, errors.New("read system events")
	}
	return out, nil
}

func (s *Store) readOnly(ctx context.Context, fn func(context.Context, *sql.Tx) error) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := s.acquire(ctx); err != nil {
		return err
	}
	defer s.release()
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	return fn(ctx, tx)
}
