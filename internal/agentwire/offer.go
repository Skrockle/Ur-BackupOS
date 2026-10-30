package agentwire

import "time"

// Offer describes a controller-bound execution. It carries no bearer token,
// secret, command or path and is not sufficient permission to launch a native
// operation. Source-profile/secret/helper admission remains a separate gate.
// OfferVersion deliberately rejects old offers with no durable start binding.
const OfferVersion = 2

type Offer struct {
	ProtocolVersion int       `json:"protocol_version"`
	JobID           string    `json:"job_id"`
	ExecutionID     string    `json:"execution_id"`
	PolicyID        string    `json:"policy_id"`
	SourceID        string    `json:"source_id"`
	RepositoryID    string    `json:"repository_id"`
	Operation       string    `json:"operation"`
	LeaseUntil      time.Time `json:"lease_until"`
	StartBefore     time.Time `json:"start_before"`
}

// SameExecution compares metadata bindings only; it grants no operation rights.
func SameExecution(a, b Offer) bool {
	return a.ProtocolVersion == b.ProtocolVersion && a.JobID == b.JobID && a.ExecutionID == b.ExecutionID && a.PolicyID == b.PolicyID && a.SourceID == b.SourceID && a.RepositoryID == b.RepositoryID && a.Operation == b.Operation && a.StartBefore.Equal(b.StartBefore)
}
