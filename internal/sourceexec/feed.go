package sourceexec

import (
	"context"
	"encoding/json"
	"io"
	"time"
	"ur-backupos/internal/agentwire"
	"ur-backupos/internal/processwatch"
)

// Feed writes the existing plan and bounded heartbeats. observed normally comes
// from agentclient.Watch.CurrentOffer, never a browser-supplied lease. The caller
// retains this goroutine until launcher Wait, then cancels it. Parent loss closes
// the pipe; no automatic restart or backend success is produced here.
func Feed(ctx context.Context, writer io.WriteCloser, plan Plan, observed func() (agentwire.Offer, error)) error {
	defer writer.Close()
	stop := context.AfterFunc(ctx, func() { writer.Close() })
	defer stop()
	if ctx.Err() != nil || observed == nil {
		return ErrPlan
	}
	current, e := observed()
	if e != nil || ctx.Err() != nil || !agentwire.SameExecution(current, plan.Offer) || current.LeaseUntil.Before(plan.Offer.LeaseUntil) {
		return ErrPlan
	}
	plan.Offer = current
	data, e := json.Marshal(plan)
	if e != nil {
		return ErrPlan
	}
	if _, e = DecodePlan(data, time.Now().UTC()); e != nil {
		return ErrPlan
	}
	line := append(data, '\n')
	if n, e := writer.Write(line); e != nil || n != len(line) {
		return ErrPlan
	}
	err := processwatch.FeedHeartbeats(ctx, writer, plan.Offer.ExecutionID, plan.Offer.LeaseUntil, func() (time.Time, error) {
		current, e := observed()
		if e != nil || !agentwire.SameExecution(current, plan.Offer) {
			return time.Time{}, ErrPlan
		}
		return current.LeaseUntil, nil
	})
	if err != nil {
		return ErrPlan
	}
	return nil
}
