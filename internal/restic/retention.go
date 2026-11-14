package restic

import (
	"context"
	"time"

	"ur-backupos/internal/archives"
	"ur-backupos/internal/jobs"
	"ur-backupos/internal/state"
)

// RetentionCandidates maps the verified native snapshot inventory of the
// repository bound to the claim into the archive retention model and returns
// the bounded verdicts. Restic snapshots are independent for retention
// purposes: dedup is repack-scoped to prune, so the catalogue carries no base
// chains. The result is a computation, never permission to delete: native
// forget/prune, resource locks and a fresh state check are separate
// obligations.
func (a *Adapter) RetentionCandidates(ctx context.Context, c state.Claim, policy archives.RetentionPolicy, pinned []string, now time.Time) ([]archives.Verdict, error) {
	ctx, leave, err := a.enter(ctx)
	if err != nil {
		return nil, err
	}
	defer leave()
	b, err := a.binding(ctx, c)
	if err != nil {
		return nil, err
	}
	a.mu.Lock()
	ready, busy, fenced := a.recovered, a.active[c.ExecutionID], len(a.uncertain) > 0
	a.mu.Unlock()
	if fenced {
		return nil, jobs.ErrAdapterFenced
	}
	if !ready || busy {
		return nil, ErrUncertain
	}
	var verdicts []archives.Verdict
	err = a.withPassword(ctx, c, b, func(password []byte, creds *s3Credentials) error {
		points, e := a.nativeInventory(ctx, b, password, creds)
		if e != nil {
			return e
		}
		catalog := make([]archives.Point, 0, len(points))
		stamps := make(map[string]time.Time, len(points))
		for _, point := range points {
			catalog = append(catalog, archives.Point{ID: point.ID, Committed: true})
			stamps[point.ID] = point.Time.UTC()
		}
		verdicts, err = archives.Retention(catalog, stamps, pinned, policy, now)
		return err
	})
	if err != nil {
		return nil, err
	}
	return verdicts, nil
}
