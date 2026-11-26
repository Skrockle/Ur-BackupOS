package server

import (
	"context"
	"time"

	"ur-backupos/internal/monitoring"
)

func (s *Server) startJobMetrics(ctx context.Context) func() {
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		if ctx.Err() != nil {
			return
		}
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for ctx.Err() == nil {
			counts, err := s.state.ObserveJobStates(ctx)
			s.jobMetrics.ObserveJobs(time.Now().UTC(), monitoring.JobCounts(counts), err == nil)
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	return func() { cancel(); <-done }
}
