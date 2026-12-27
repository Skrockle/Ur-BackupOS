package state

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// RestoredPoints lists the backup jobs from which a restore was completed. The
// caller filters by what its viewer may see; nothing else of the restore
// requests leaves the store.
func (s *Store) RestoredPoints(ctx context.Context) (map[string]bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := s.acquire(ctx); err != nil {
		return nil, err
	}
	defer s.release()
	points := map[string]bool{}
	if s.schema < 11 { // no restore requests yet
		return points, nil
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, errors.New("read restored points")
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, "SELECT DISTINCT q.point_job_id FROM restore_requests q JOIN job_runs r ON r.job_id=q.job_id WHERE r.kind='restore' AND r.state='succeeded' LIMIT ?", maxObjects)
	if err != nil {
		return nil, errors.New("read restored points")
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, errors.New("read restored points")
		}
		points[id] = true
	}
	if rows.Err() != nil {
		return nil, errors.New("read restored points")
	}
	return points, nil
}
