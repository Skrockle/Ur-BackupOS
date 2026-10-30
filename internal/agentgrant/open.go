// Package agentgrant decrypts only fully bound agent delivery envelopes. A
// successful open is not source admission or a confirmed backup completion.
package agentgrant

import (
	"time"
	"ur-backupos/internal/agentwire"
	"ur-backupos/internal/secrets"
)

func Open(ciphertext []byte, identity string, expected agentwire.Offer, agentID, repositoryID, configDigest string, now time.Time) ([]byte, error) {
	plain, e := secrets.Unseal(ciphertext, identity)
	if e != nil {
		return nil, e
	}
	defer clear(plain)
	return agentwire.DecodeSecretPayload(plain, expected, agentID, repositoryID, configDigest, now)
}
