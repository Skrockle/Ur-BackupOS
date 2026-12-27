package state

import (
	"context"
	"database/sql"
	"errors"
)

// ClaimScope describes the finite capabilities of a trusted internal executor.
// It does not grant wire callers permission to create or execute jobs.
type ClaimScope struct {
	PolicyIDs, Kinds []string
	// RestoreOnly names policies whose bindings contribute restore capability
	// only. They stay in PolicyIDs so the restore capability can name them, but
	// every other kind (backup, archive, prune, catalog and unknown kinds) is
	// refused for them: fail-closed, no local backup authority for a policy
	// whose source is executed by another owner.
	RestoreOnly []string
	Restores    []RestoreClaimCapability
	Catalogs    []CatalogClaimCapability
	// ReconcileOnly hands out unfinished executions for inspection and never a
	// queued job.
	ReconcileOnly bool
}

const RestoreWholeRoot = "whole-root"
const RestoreLiteralV2 = "literal-v2"

type RestoreClaimCapability struct {
	PolicyID, DestinationID, DestinationDigest, Selection string
}

func (s ClaimScope) Clone() ClaimScope {
	return ClaimScope{PolicyIDs: append([]string(nil), s.PolicyIDs...), Kinds: append([]string(nil), s.Kinds...), RestoreOnly: append([]string(nil), s.RestoreOnly...), Restores: append([]RestoreClaimCapability(nil), s.Restores...), Catalogs: append([]CatalogClaimCapability(nil), s.Catalogs...), ReconcileOnly: s.ReconcileOnly}
}

func (s ClaimScope) Validate() error {
	if len(s.PolicyIDs) < 1 || len(s.PolicyIDs) > 32 || len(s.Kinds) < 1 || len(s.Kinds) > 5 {
		return errors.New("invalid executor claim scope")
	}
	policies, kinds := map[string]bool{}, map[string]bool{}
	for _, id := range s.PolicyIDs {
		if !validID(id) || policies[id] {
			return errors.New("invalid executor policy scope")
		}
		policies[id] = true
	}
	for _, kind := range s.Kinds {
		if kinds[kind] || (kind != "backup" && kind != "restore" && kind != "archive" && kind != "prune" && kind != CatalogJob) {
			return errors.New("invalid executor operation scope")
		}
		kinds[kind] = true
	}
	restoreOnly := map[string]bool{}
	for _, id := range s.RestoreOnly {
		if !policies[id] || restoreOnly[id] {
			return errors.New("invalid restore-only policy scope")
		}
		restoreOnly[id] = true
	}
	if err := s.validateCatalogs(policies, kinds); err != nil {
		return err
	}
	for _, capability := range s.Catalogs {
		if restoreOnly[capability.PolicyID] {
			return errors.New("restore-only policy without catalog capability")
		}
	}
	if len(s.Restores) > 256 {
		return errors.New("too many restore capabilities")
	}
	if len(s.Restores) != 0 {
		if !kinds["restore"] {
			return errors.New("restore capabilities without operation")
		}
		covered, seen := map[string]bool{}, map[string]bool{}
		for _, capability := range s.Restores {
			key := capability.PolicyID + ":" + capability.DestinationID
			if !policies[capability.PolicyID] || !validID(capability.DestinationID) || !validFingerprint(capability.DestinationDigest) || (capability.Selection != RestoreWholeRoot && capability.Selection != RestoreLiteralV2) || seen[key] {
				return errors.New("invalid restore capability")
			}
			seen[key] = true
			covered[capability.PolicyID] = true
		}
		for policy := range policies {
			if !covered[policy] {
				return errors.New("restore policy without capabilities")
			}
		}
	}
	return nil
}

// allowsRestore runs inside the same claim transaction, before any attempt or
// lock is acquired. Empty capabilities retain historical trusted scope semantics.
func (s ClaimScope) allowsRestore(ctx context.Context, db schemaReader, c Claim) (bool, error) {
	if c.Kind != "restore" || len(s.Restores) == 0 {
		return true, nil
	}
	request, err := readRestoreRequest(ctx, db, c.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if request.PolicyID != c.PolicyID {
		return false, errRestoreRequest
	}
	for _, capability := range s.Restores {
		if capability.PolicyID == c.PolicyID && capability.DestinationID == request.DestinationID && capability.DestinationDigest == request.DestinationDigest && (capability.Selection == RestoreLiteralV2 || capability.Selection == RestoreWholeRoot && len(request.Paths) == 1 && request.Paths[0] == ".") {
			return true, nil
		}
	}
	return false, nil
}
func (s ClaimScope) allows(c Claim) bool {
	if s.ReconcileOnly && !c.Reconciling {
		return false
	}
	policy, kind, restoreOnly := false, false, false
	for _, id := range s.PolicyIDs {
		if id == c.PolicyID {
			policy = true
		}
	}
	for _, k := range s.Kinds {
		if k == c.Kind {
			kind = true
		}
	}
	for _, id := range s.RestoreOnly {
		if id == c.PolicyID {
			restoreOnly = true
		}
	}
	return policy && kind && !(restoreOnly && c.Kind != "restore")
}
