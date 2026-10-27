package server

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"ur-backupos/internal/access"
)

// BootstrapBindings is shared by offline identity administration and New.
// Returned slices are owned copies; agent identities require the managed store.
func (cfg Config) BootstrapBindings() (map[string]access.Principal, error) {
	if len(cfg.Clients) == 0 || len(cfg.Clients) > 32 {
		return nil, errors.New("invalid bootstrap identity count")
	}
	principals := make(map[string]access.Principal, len(cfg.Clients))
	identityIDs := make(map[string]bool, len(cfg.Clients))
	for _, c := range cfg.Clients {
		raw, err := hex.DecodeString(c.Fingerprint)
		if err != nil || len(raw) != sha256.Size || hex.EncodeToString(raw) != c.Fingerprint || principals[c.Fingerprint].ID != "" {
			return nil, errors.New("invalid server client identity")
		}
		if c.ID == "" && (c.Role == string(access.DevelopmentStatus) || c.Role == string(access.Scraper)) {
			c.ID = c.Fingerprint
		}
		principal := access.Principal{ID: c.ID, Role: access.Role(c.Role), SourceIDs: slices.Clone(c.SourceIDs), RepositoryIDs: slices.Clone(c.RepositoryIDs)}
		if principal.Validate() != nil || principal.Role == access.Agent || principal.ID == "local-admin" || identityIDs[principal.ID] {
			return nil, errors.New("invalid server identity binding")
		}
		identityIDs[principal.ID] = true
		principals[c.Fingerprint] = principal
	}
	return principals, nil
}
