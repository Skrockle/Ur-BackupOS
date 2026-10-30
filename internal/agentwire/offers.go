package agentwire

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"time"
	"ur-backupos/internal/identifiers"
	"ur-backupos/internal/strictjson"
)

const MaxOffersBytes = 16 << 10

// Binding comes from the agent's protected local source configuration, never
// from the controller response. Policy IDs map to registered local profiles.
type Binding struct {
	SourceID     string   `json:"source_id"`
	RepositoryID string   `json:"repository_id"`
	PolicyIDs    []string `json:"policy_ids"`
}

func validExecutionID(value string) bool {
	raw, e := hex.DecodeString(value)
	return e == nil && len(raw) == 16 && hex.EncodeToString(raw) == value
}
func (b Binding) Valid() bool {
	if !identifiers.Valid(b.SourceID) || !identifiers.Valid(b.RepositoryID) || len(b.PolicyIDs) < 1 || len(b.PolicyIDs) > 32 {
		return false
	}
	seen := map[string]bool{}
	for _, id := range b.PolicyIDs {
		if !identifiers.Valid(id) || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

// DecodeOffers rejects the entire response if any offer violates the local
// binding or bounds. It provides no source/helper/secret launch permission.
func DecodeOffers(data []byte, b Binding, now time.Time) ([]Offer, error) {
	if !b.Valid() || now.Year() < 2000 || now.Year() >= 2200 || len(data) < 2 || len(data) > MaxOffersBytes {
		return nil, ErrMessage
	}
	var offers []Offer
	if strictjson.Decode(data, &offers) != nil || offers == nil || len(offers) > 8 {
		return nil, ErrMessage
	}
	var fields []map[string]json.RawMessage
	if json.Unmarshal(data, &fields) != nil || len(fields) != len(offers) {
		return nil, ErrMessage
	}
	jobs, executions := map[string]bool{}, map[string]bool{}
	allowed := map[string]bool{}
	for _, id := range b.PolicyIDs {
		allowed[id] = true
	}
	for index, offer := range offers {
		raw, present := fields[index]["start_before"]
		if !present || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			return nil, ErrMessage
		}
		if offer.ProtocolVersion != OfferVersion || (!offer.StartBefore.IsZero() && (offer.StartBefore.Year() < 2000 || offer.StartBefore.Year() >= 2200)) || !identifiers.Valid(offer.JobID) || !validExecutionID(offer.ExecutionID) || !allowed[offer.PolicyID] || offer.SourceID != b.SourceID || offer.RepositoryID != b.RepositoryID || offer.Operation != "backup" || !now.Before(offer.LeaseUntil) || offer.LeaseUntil.After(now.Add(10*time.Minute)) || jobs[offer.JobID] || executions[offer.ExecutionID] {
			return nil, ErrMessage
		}
		jobs[offer.JobID] = true
		executions[offer.ExecutionID] = true
	}
	return offers, nil
}
