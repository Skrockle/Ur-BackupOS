package sourceexec

import (
	"context"
	"encoding/json"
	"io"
	"time"
	"ur-backupos/internal/agentwire"
	"ur-backupos/internal/processwatch"
)

// FeedRestore consumes current internal claim observations, not agent reports or
// browser-supplied leases. Caller joins the feed after launcher Wait.
func FeedRestore(ctx context.Context, writer io.WriteCloser, p RestorePlan, observed func() (agentwire.Offer, error)) error {
	defer writer.Close()
	stop := context.AfterFunc(ctx, func() { writer.Close() })
	defer stop()
	if ctx.Err() != nil || observed == nil {
		return ErrPlan
	}
	current, err := observed()
	if err != nil || ctx.Err() != nil || !agentwire.SameExecution(current, p.Offer) || current.LeaseUntil.Before(p.Offer.LeaseUntil) {
		return ErrPlan
	}
	p.Offer = current
	data, err := json.Marshal(p)
	if err != nil {
		return ErrPlan
	}
	if _, err := DecodeRestorePlan(data, time.Now().UTC()); err != nil {
		return ErrPlan
	}
	line := append(data, '\n')
	if n, err := writer.Write(line); err != nil || n != len(line) {
		return ErrPlan
	}
	if err := processwatch.FeedHeartbeats(ctx, writer, p.Offer.ExecutionID, p.Offer.LeaseUntil, func() (time.Time, error) {
		current, err := observed()
		if err != nil || !agentwire.SameExecution(current, p.Offer) {
			return time.Time{}, ErrPlan
		}
		return current.LeaseUntil, nil
	}); err != nil {
		return ErrPlan
	}
	return nil
}
