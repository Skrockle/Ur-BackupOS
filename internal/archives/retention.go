// Retention classifies a point catalogue into kept and deletable candidates.
// The result is a computation, never permission to delete: native maintenance,
// resource locks and a fresh state check are separate obligations. Uncommitted
// points are never retention candidates.
package archives

import (
	"errors"
	"fmt"
	"sort"
	"time"
)

// RetentionPolicy bounds what retention may release. Window is the protection
// window (RPO/Schutzfrist); KeepLast keeps the newest N points regardless of
// age (0 disables the rule).
type RetentionPolicy struct {
	Window   time.Duration
	KeepLast int
}

// Verdict carries one point's classification. DeleteAt is the earliest time
// the protection window alone would release the point; pinned and base
// verdicts never carry one (their fate is bound to the dependent's recheck).
type Verdict struct {
	ID       string    `json:"id"`
	Kept     bool      `json:"kept"`
	Reason   string    `json:"reason,omitempty"`
	DeleteAt time.Time `json:"delete_at,omitempty"`
}

// Retention evaluates the catalogue at now. Reasons claim points in this
// order: explicit pins, bases of kept points (transitively), the newest
// KeepLast points, then the protection window. Everything else is a deletion
// candidate at now.
func Retention(points []Point, stamps map[string]time.Time, pinned []string, policy RetentionPolicy, now time.Time) ([]Verdict, error) {
	if policy.Window < time.Minute || policy.Window > 10*365*24*time.Hour {
		return nil, errors.New("invalid retention window")
	}
	if now.Before(time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)) || now.After(time.Date(2200, 1, 1, 0, 0, 0, 0, time.UTC)) {
		return nil, errors.New("invalid retention clock")
	}
	catalog := make(map[string]Point, len(points))
	for _, point := range points {
		if _, exists := catalog[point.ID]; exists || point.ID == "" {
			return nil, fmt.Errorf("%w: %q", ErrInvalidCatalog, point.ID)
		}
		if !point.Committed {
			return nil, fmt.Errorf("%w: %q", ErrUncommitted, point.ID)
		}
		catalog[point.ID] = point
		ts, ok := stamps[point.ID]
		if !ok || ts.After(now) {
			return nil, fmt.Errorf("%w: %q missing retention timestamp", ErrInvalidCatalog, point.ID)
		}
	}
	pinSet := make(map[string]bool, len(pinned))
	for _, id := range pinned {
		if _, exists := catalog[id]; !exists {
			return nil, fmt.Errorf("%w: %q", ErrMissingPoint, id)
		}
		pinSet[id] = true
	}
	// The bases of every kept point are protected transitively; the kept map
	// marks nodes before recursion, so cycles terminate and report themselves
	// through the closure owner instead.
	kept := map[string]string{}
	var protectBases func(string)
	protectBases = func(id string) {
		for _, dep := range catalog[id].DependsOn {
			if _, done := kept[dep]; !done {
				kept[dep] = "base"
				protectBases(dep)
			}
		}
	}
	for id := range pinSet {
		kept[id] = "pinned"
		protectBases(id)
	}
	windowStart := now.Add(-policy.Window)
	for id := range catalog {
		if _, done := kept[id]; !done && stamps[id].After(windowStart) {
			kept[id] = "window"
			protectBases(id)
		}
	}
	if policy.KeepLast > 0 {
		var candidates []string
		for id := range catalog {
			if _, done := kept[id]; !done {
				candidates = append(candidates, id)
			}
		}
		sort.Slice(candidates, func(i, j int) bool {
			if !stampOf(stamps, candidates[i]).Equal(stampOf(stamps, candidates[j])) {
				return stampOf(stamps, candidates[i]).After(stampOf(stamps, candidates[j]))
			}
			return candidates[i] < candidates[j]
		})
		if len(candidates) > policy.KeepLast {
			candidates = candidates[:policy.KeepLast]
		}
		for _, id := range candidates {
			if _, done := kept[id]; !done {
				kept[id] = "newest"
				protectBases(id)
			}
		}
	}
	verdicts := make([]Verdict, 0, len(catalog))
	for id := range catalog {
		reason := kept[id]
		v := Verdict{ID: id, Kept: reason != "", Reason: reason}
		if reason != "pinned" && reason != "base" {
			v.DeleteAt = stamps[id].Add(policy.Window)
		}
		verdicts = append(verdicts, v)
	}
	sort.Slice(verdicts, func(i, j int) bool { return verdicts[i].ID < verdicts[j].ID })
	return verdicts, nil
}

func stampOf(stamps map[string]time.Time, id string) time.Time { return stamps[id] }
