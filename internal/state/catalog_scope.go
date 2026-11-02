package state

import (
	"context"
	"errors"
)

type CatalogClaimCapability struct{ PolicyID, DestinationID, DestinationDigest string }

func (s ClaimScope) validateCatalogs(policies, kinds map[string]bool) error {
	if len(s.Catalogs) > 256 || (kinds[CatalogJob] && len(s.Catalogs) == 0) || (!kinds[CatalogJob] && len(s.Catalogs) != 0) {
		return errors.New("invalid catalog capabilities")
	}
	covered, seen := map[string]bool{}, map[string]bool{}
	for _, c := range s.Catalogs {
		key := c.PolicyID + ":" + c.DestinationID
		if !policies[c.PolicyID] || !validID(c.DestinationID) || !validFingerprint(c.DestinationDigest) || seen[key] {
			return errors.New("invalid catalog capability")
		}
		seen[key] = true
		covered[c.PolicyID] = true
	}
	if kinds[CatalogJob] {
		for policy := range policies {
			if !covered[policy] {
				return errors.New("catalog policy without capability")
			}
		}
	}
	return nil
}
func (s ClaimScope) allowsCatalog(ctx context.Context, db schemaReader, c Claim) (bool, error) {
	if c.Kind != CatalogJob {
		return true, nil
	}
	r, err := readCatalogRequest(ctx, db, c.ID)
	if err != nil || r.PolicyID != c.PolicyID || !catalogPointMatches(ctx, db, r) {
		return false, errCatalogRequest
	}
	for _, cap := range s.Catalogs {
		if cap.PolicyID == c.PolicyID && cap.DestinationID == r.DestinationID && cap.DestinationDigest == r.DestinationDigest {
			return true, nil
		}
	}
	return false, nil
}
