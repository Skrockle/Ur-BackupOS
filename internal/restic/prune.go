package restic

import (
	"context"
	"time"

	"ur-backupos/internal/archives"
	"ur-backupos/internal/jobs"
	"ur-backupos/internal/state"
)

// PruneOutcome reports the durable pins fed into the fresh computation, the
// verdicts, and the snapshot IDs removed by the native forget execution. It
// is an execution record, never permission to delete: the repack prune and
// the administration-state gate are separate obligations.
type PruneOutcome struct {
	Pins      []string
	Verdicts  []archives.Verdict
	Forgotten []string
}

// pruneArgs collects the forget arguments: only deletion candidates with a
// valid native snapshot digest. Kept points never become forget arguments.
func pruneArgs(verdicts []archives.Verdict) []string {
	ids := make([]string, 0, len(verdicts))
	for _, v := range verdicts {
		if !v.Kept && digestID(v.ID) {
			ids = append(ids, v.ID)
		}
	}
	return ids
}

// durablePins maps the durable pins of one repository into the retention
// computation. Pins are protection records and come only from the shared
// store; callers cannot inject them.
func durablePins(ctx context.Context, store *state.Store, repositoryID string) ([]string, error) {
	all, err := store.RetentionPins(ctx)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(all))
	for _, pin := range all {
		if pin.RepositoryID == repositoryID {
			ids = append(ids, pin.SnapshotID)
		}
	}
	return ids, nil
}

// Prune classifies the verified native inventory of the repository bound to
// the claim with the durable pins of that repository and forgets the deletion
// candidates with a native forget (snapshot metadata only; the data blocks
// stay until the separate repack stage). The verdicts are computed fresh in
// the same call and never accepted from the caller, so a stale controller
// state cannot grant deletion permission. The post-condition is verified
// against a fresh verified inventory before the outcome is reported.
func (a *Adapter) Prune(ctx context.Context, c state.Claim, policy archives.RetentionPolicy, now time.Time) (PruneOutcome, error) {
	ctx, leave, err := a.enter(ctx)
	if err != nil {
		return PruneOutcome{}, err
	}
	defer leave()
	b, err := a.binding(ctx, c)
	if err != nil {
		return PruneOutcome{}, err
	}
	a.mu.Lock()
	ready, busy, fenced := a.recovered, a.active[c.ExecutionID], len(a.uncertain) > 0
	a.mu.Unlock()
	if fenced {
		return PruneOutcome{}, jobs.ErrAdapterFenced
	}
	if !ready || busy {
		return PruneOutcome{}, ErrUncertain
	}
	return a.pruneInternal(ctx, c, b, policy, now)
}

// pruneInternal applies the fresh retention computation and the native forget.
// The gates are the caller's obligation: it holds the execution admission, the
// resource locks and the verified binding.
func (a *Adapter) pruneInternal(ctx context.Context, c state.Claim, b Binding, policy archives.RetentionPolicy, now time.Time) (PruneOutcome, error) {
	pins, err := durablePins(ctx, a.config.Store, b.RepositoryID)
	if err != nil {
		return PruneOutcome{}, err
	}
	var outcome PruneOutcome
	err = a.withPassword(ctx, c, b, func(password []byte, creds *s3Credentials) error {
		points, manifests, e := a.nativeInventoryWithManifests(ctx, b, password, creds)
		if e != nil {
			return e
		}
		catalog := make([]archives.Point, 0, len(points))
		stamps := make(map[string]time.Time, len(points))
		for _, point := range points {
			catalog = append(catalog, archives.Point{ID: point.ID, Committed: true})
			stamps[point.ID] = point.Time.UTC()
		}
		verdicts, e := archives.Retention(catalog, stamps, pins, policy, now)
		if e != nil {
			return e
		}
		outcome.Pins = append([]string(nil), pins...)
		outcome.Verdicts = verdicts
		ids := pruneArgs(verdicts)
		if len(ids) == 0 {
			outcome.Forgotten = []string{}
			return nil
		}
		// A launcher manifest snapshot leaves together with the data point of
		// its execution and never alone: a kept point keeps its manifest.
		companions := manifestCompanions(ids, points, manifests)
		args := make([]string, 0, len(ids)+len(companions)+1)
		args = append(args, "forget")
		args = append(args, ids...)
		args = append(args, companions...)
		if _, e = a.engine.invoke(ctx, b, password, creds, time.Time{}, args...); e != nil {
			return e
		}
		points, manifests, e = a.nativeInventoryWithManifests(ctx, b, password, creds)
		if e != nil {
			return e
		}
		left := make(map[string]bool, len(points)+len(manifests))
		for _, point := range points {
			left[point.ID] = true
		}
		for _, point := range manifests {
			left[point.ID] = true
		}
		for _, id := range companions {
			if left[id] {
				return ErrUncertain
			}
		}
		forgotten := make([]string, 0, len(ids))
		for _, id := range ids {
			if left[id] {
				return ErrUncertain
			}
			forgotten = append(forgotten, id)
		}
		for _, v := range verdicts {
			if v.Kept && !left[v.ID] {
				return ErrUncertain
			}
		}
		outcome.Forgotten = forgotten
		return nil
	})
	if err != nil {
		return PruneOutcome{}, err
	}
	return outcome, nil
}

// manifestCompanions returns the manifest snapshot IDs attributed to the same
// execution as one of the forgotten data points. A manifest without a forgotten
// data point is never selected, and a data point without a manifest simply has
// none.
func manifestCompanions(forgotten []string, points, manifests []Snapshot) []string {
	gone := make(map[string]bool, len(forgotten))
	for _, id := range forgotten {
		gone[id] = true
	}
	executions := map[string]bool{}
	for _, point := range points {
		if !gone[point.ID] {
			continue
		}
		if _, _, _, execution, err := executionFromTags(point.Tags); err == nil {
			executions[execution] = true
		}
	}
	ids := []string{}
	for _, manifest := range manifests {
		if _, _, _, execution, err := manifestAttribution(manifest); err == nil && executions[execution] {
			ids = append(ids, manifest.ID)
		}
	}
	return ids
}
