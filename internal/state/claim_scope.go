package state

import "errors"

// ClaimScope describes the finite capabilities of a trusted internal executor.
// It does not grant wire callers permission to create or execute jobs.
type ClaimScope struct{ PolicyIDs, Kinds []string }

func (s ClaimScope) Validate() error {
	if len(s.PolicyIDs) < 1 || len(s.PolicyIDs) > 32 || len(s.Kinds) < 1 || len(s.Kinds) > 4 {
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
		if kinds[kind] || (kind != "backup" && kind != "restore" && kind != "archive" && kind != "prune") {
			return errors.New("invalid executor operation scope")
		}
		kinds[kind] = true
	}
	return nil
}
func (s ClaimScope) allows(c Claim) bool {
	policy, kind := false, false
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
	return policy && kind
}
