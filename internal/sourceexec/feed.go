package sourceexec

import (
	"context"
	"encoding/json"
	"io"
	"time"
	"ur-backupos/internal/agentwire"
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
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for sequence := uint64(1); sequence <= 604800; sequence++ {
		select {
		case <-ctx.Done():
			return ErrPlan
		case <-ticker.C:
		}
		current, e := observed()
		if e != nil || ctx.Err() != nil || !agentwire.SameExecution(current, plan.Offer) {
			return ErrPlan
		}
		h := Heartbeat{Format: 1, ExecutionID: current.ExecutionID, Sequence: sequence, LeaseUntil: current.LeaseUntil}
		data, e = json.Marshal(h)
		if e != nil {
			return ErrPlan
		}
		if _, e = decodeHeartbeat(data, plan, sequence-1, plan.Offer.LeaseUntil, time.Now().UTC()); e != nil {
			return ErrPlan
		}
		line = append(data, '\n')
		if n, e := writer.Write(line); e != nil || n != len(line) {
			return ErrPlan
		}
		plan.Offer.LeaseUntil = current.LeaseUntil
	}
	return ErrPlan
}
