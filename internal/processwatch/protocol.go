// Package processwatch shares bounded native launcher supervision. It grants
// no claim, secret, target, process-start policy or backend-commit authority.
package processwatch

import (
	"errors"
	"time"
	"ur-backupos/internal/backuptags"
	"ur-backupos/internal/strictjson"
)

const MaxHeartbeatBytes = 512
const HeartbeatWindow = 5 * time.Second

var ErrProtocol = errors.New("launcher supervision rejected")

type Heartbeat struct {
	Format      int       `json:"format"`
	ExecutionID string    `json:"execution_id"`
	Sequence    uint64    `json:"sequence"`
	LeaseUntil  time.Time `json:"lease_until"`
}

func DecodeHeartbeat(data []byte, execution string, sequence uint64, lease, now time.Time) (Heartbeat, error) {
	var h Heartbeat
	if !backuptags.ValidRandom(execution) || sequence >= 604800 || len(data) == 0 || len(data) > MaxHeartbeatBytes || strictjson.Decode(data, &h) != nil || h.Format != 1 || h.ExecutionID != execution || h.Sequence == 0 || h.Sequence != sequence+1 || h.Sequence > 604800 || h.LeaseUntil.Before(lease) || !now.Before(h.LeaseUntil) || h.LeaseUntil.After(now.Add(10*time.Minute)) {
		return Heartbeat{}, ErrProtocol
	}
	return h, nil
}
