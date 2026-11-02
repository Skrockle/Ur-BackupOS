package restic

import (
	"sort"
	"ur-backupos/internal/privatefs"
)

// The private fingerprint already binds the original root path and identity.
// Persist scope explicitly so recovery never discovers authority in a journal.
type restoreDestinationPin struct {
	ID           string `json:"id"`
	PolicyID     string `json:"policy_id"`
	SourceID     string `json:"source_id"`
	RepositoryID string `json:"repository_id"`
	Digest       string `json:"digest"`
}

func restoreDestinationPins(c Config) ([]restoreDestinationPin, error) {
	if !c.RestoreTargets {
		if len(c.RestoreDestinations) != 0 || c.RestoreJobs || c.RestoreLiteralV2 || c.CatalogJobs {
			return nil, ErrUnavailable
		}
		return nil, nil
	}
	if c.SourceProcess == nil || len(c.RestoreDestinations) < 1 || len(c.RestoreDestinations) > 32 {
		return nil, ErrUnavailable
	}
	type rootFact struct{ id, path, identity string }
	roots := []rootFact{}
	pins := make([]restoreDestinationPin, 0, len(c.RestoreDestinations))
	seen := map[string]bool{}
	for _, d := range c.RestoreDestinations {
		if !d.Valid() || seen[d.ID()+":"+d.PolicyID()] || validateRestoreDestinationRoots(c, d) != nil {
			return nil, ErrIdentity
		}
		seen[d.ID()+":"+d.PolicyID()] = true
		found := false
		for _, b := range c.Bindings {
			if b.PolicyID == d.PolicyID() && b.SourceID == d.SourceID() && b.RepositoryID == d.RepositoryID() {
				found = true
				break
			}
		}
		if !found {
			return nil, ErrIdentity
		}
		parent, err := d.OpenParent()
		if err != nil {
			return nil, ErrIdentity
		}
		info, err := parent.Stat(".")
		path := parent.Name()
		parent.Close()
		if err != nil {
			return nil, ErrIdentity
		}
		identity, err := privatefs.DirectoryIdentity(info)
		if err != nil {
			return nil, ErrIdentity
		}
		for _, other := range roots {
			same := other.id == d.ID() && other.path == path && other.identity == identity
			if !same && (other.id == d.ID() || other.identity == identity || contained(other.path, path) || contained(path, other.path)) {
				return nil, ErrIdentity
			}
		}
		roots = append(roots, rootFact{d.ID(), path, identity})
		pins = append(pins, restoreDestinationPin{d.ID(), d.PolicyID(), d.SourceID(), d.RepositoryID(), d.Fingerprint()})
	}
	if c.RestoreJobs || c.CatalogJobs {
		covered := map[string]bool{}
		for _, pin := range pins {
			covered[pin.PolicyID] = true
		}
		for _, binding := range c.Bindings {
			if !covered[binding.PolicyID] {
				return nil, ErrIdentity
			}
		}
	}
	sort.Slice(pins, func(i, j int) bool {
		if pins[i].ID == pins[j].ID {
			return pins[i].PolicyID < pins[j].PolicyID
		}
		return pins[i].ID < pins[j].ID
	})
	return pins, nil
}
