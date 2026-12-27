package state

import (
	"context"
	"errors"
	"time"
)

// JobStateCounts contains only fixed aggregate states and never key, job or
// repository metadata. It describes the store, not native outcome health.
type JobStateCounts struct{ Queued, Running, Reconciling, Succeeded, Failed uint64 }

// ObserveJobStates does not queue behind operations using the Store. A skipped
// or failed observation is not current business data. The short budget bounds
// the one read while it holds the same existing Store gate.
func (s *Store) ObserveJobStates(ctx context.Context) (JobStateCounts, error) {
	ctx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	unavailable := errors.New("job observation unavailable")
	select {
	case s.gate <- struct{}{}:
		defer s.release()
	default:
		return JobStateCounts{}, unavailable
	}
	if s.closed || s.schema != schemaVersion || ctx.Err() != nil {
		return JobStateCounts{}, unavailable
	}
	var c JobStateCounts
	var total uint64
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(state='queued'),0), COALESCE(SUM(state='running'),0), COALESCE(SUM(state='reconciling'),0), COALESCE(SUM(state='succeeded'),0), COALESCE(SUM(state='failed'),0) FROM job_runs`).Scan(&total, &c.Queued, &c.Running, &c.Reconciling, &c.Succeeded, &c.Failed)
	if err != nil || ctx.Err() != nil || total > uint64(maxJobs) || c.Queued+c.Running+c.Reconciling+c.Succeeded+c.Failed != total {
		return JobStateCounts{}, unavailable
	}
	return c, nil
}
