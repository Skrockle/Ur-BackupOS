package processwatch

import (
	"context"
	"encoding/json"
	"io"
	"time"
)

// FeedHeartbeats writes only bounded lease observations. The actual launcher
// owner validates each operation binding and owns writer cancellation/closure.
func FeedHeartbeats(ctx context.Context, writer io.Writer, execution string, lease time.Time, observed func() (time.Time, error)) error {
	if writer == nil || observed == nil || ctx.Err() != nil {
		return ErrProtocol
	}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for sequence := uint64(1); sequence <= 604800; sequence++ {
		select {
		case <-ctx.Done():
			return ErrProtocol
		case <-ticker.C:
		}
		current, err := observed()
		if err != nil || ctx.Err() != nil {
			return ErrProtocol
		}
		h := Heartbeat{1, execution, sequence, current}
		data, err := json.Marshal(h)
		if err != nil {
			return ErrProtocol
		}
		if _, err = DecodeHeartbeat(data, execution, sequence-1, lease, time.Now().UTC()); err != nil {
			return ErrProtocol
		}
		line := append(data, '\n')
		if n, err := writer.Write(line); err != nil || n != len(line) {
			return ErrProtocol
		}
		lease = current
	}
	return ErrProtocol
}
