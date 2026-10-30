package agentwire

import (
	"encoding/hex"
	"encoding/json"
	"time"
	"ur-backupos/internal/identifiers"
	"ur-backupos/internal/strictjson"
)

const MaxRepositorySecretBytes = 4096
const MaxSecretPayloadBytes = 16 << 10

// SecretPayload travels only inside recipient-encrypted, authenticated TLS
// delivery. It contains no internal claim token or ownership epoch.
type SecretPayload struct {
	Format             int    `json:"format"`
	AgentID            string `json:"agent_id"`
	Offer              Offer  `json:"offer"`
	Purpose            string `json:"purpose"`
	NativeRepositoryID string `json:"native_repository_id"`
	NativeConfigSHA256 string `json:"native_config_sha256"`
	Value              []byte `json:"value"`
}

func hashID(s string) bool {
	b, e := hex.DecodeString(s)
	return e == nil && len(b) == 32 && hex.EncodeToString(b) == s
}

// DecodeSecretPayload releases a value only after the complete context matches.
// Authentication of the delivering server is a separate transport obligation.
func DecodeSecretPayload(data []byte, expected Offer, agentID, repositoryID, configDigest string, now time.Time) ([]byte, error) {
	var payload SecretPayload
	defer func() { clear(payload.Value) }()
	if len(data) < 1 || len(data) > MaxSecretPayloadBytes || strictjson.Decode(data, &payload) != nil || payload.Format != 1 || !identifiers.Valid(agentID) || payload.AgentID != agentID || !hashID(repositoryID) || !hashID(configDigest) || payload.NativeRepositoryID != repositoryID || payload.NativeConfigSHA256 != configDigest || payload.Purpose != "restic-password" || !SameExecution(payload.Offer, expected) || payload.Offer.LeaseUntil.After(expected.LeaseUntil) || !now.Before(payload.Offer.LeaseUntil) || len(payload.Value) < 1 || len(payload.Value) > MaxRepositorySecretBytes {
		return nil, ErrMessage
	}
	wire, e := json.Marshal([]Offer{expected})
	if e != nil {
		return nil, ErrMessage
	}
	if _, e = DecodeOffers(wire, Binding{SourceID: expected.SourceID, RepositoryID: expected.RepositoryID, PolicyIDs: []string{expected.PolicyID}}, now); e != nil {
		return nil, ErrMessage
	}
	return append([]byte(nil), payload.Value...), nil
}
