package agentwire

import (
	"ur-backupos/internal/identifiers"
	"ur-backupos/internal/strictjson"
)

// GrantVersion versions the authenticated grant request of the dispatch owner.
const GrantVersion = 1

// MaxGrantRequestBytes bounds the request body: two identifiers and a version.
const MaxGrantRequestBytes = 512

// MaxGrantResponseBytes bounds the response: the base64 form of one age
// envelope around at most MaxSecretPayloadBytes plus JSON framing.
const MaxGrantResponseBytes = 32 << 10

// GrantRequest names one offered execution. It carries no recipient, vault
// reference, policy, source or repository: the controller derives all of them
// from its own held claim and private registration. A valid request is no
// permission; the server's live dispatch claim and vault transaction decide.
type GrantRequest struct {
	ProtocolVersion int    `json:"protocol_version"`
	JobID           string `json:"job_id"`
	ExecutionID     string `json:"execution_id"`
}

// GrantResponse carries the recipient-encrypted delivery envelope. It is opened
// only with agentgrant.Open against the expected offer and local repository
// identity; the envelope itself proves neither sender nor backup success.
type GrantResponse struct {
	Format   int    `json:"format"`
	Envelope []byte `json:"envelope"`
}

func DecodeGrantRequest(data []byte) (GrantRequest, error) {
	var r GrantRequest
	if len(data) < 2 || len(data) > MaxGrantRequestBytes || strictjson.Decode(data, &r) != nil || r.ProtocolVersion != GrantVersion || !identifiers.Valid(r.JobID) || !validExecutionID(r.ExecutionID) {
		return GrantRequest{}, ErrMessage
	}
	return r, nil
}

func DecodeGrantResponse(data []byte) ([]byte, error) {
	var r GrantResponse
	if len(data) < 2 || len(data) > MaxGrantResponseBytes || strictjson.Decode(data, &r) != nil || r.Format != 1 || len(r.Envelope) < 1 || len(r.Envelope) > MaxGrantResponseBytes {
		return nil, ErrMessage
	}
	return r.Envelope, nil
}
