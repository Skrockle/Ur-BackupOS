package state

import (
	"context"
	"errors"
	"time"
)

// Sources lists the registered sources without jobs and policies, for pages
// that only need the names. The caller filters by what its viewer may see.
func (s *Store) Sources(ctx context.Context) ([]Source, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := s.acquire(ctx); err != nil {
		return nil, err
	}
	defer s.release()
	rows, err := s.db.QueryContext(ctx, "SELECT id,kind FROM sources ORDER BY id LIMIT ?", maxObjects)
	if err != nil {
		return nil, errors.New("read sources")
	}
	defer rows.Close()
	var out []Source
	for rows.Next() {
		var source Source
		if err = rows.Scan(&source.ID, &source.Kind); err != nil {
			return nil, errors.New("read sources")
		}
		out = append(out, source)
	}
	if rows.Err() != nil {
		return nil, errors.New("read sources")
	}
	return out, nil
}
