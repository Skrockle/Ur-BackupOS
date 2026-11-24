package monitoring

import "time"

// JobCounts are persisted controller states, not a complete business snapshot.
type JobCounts struct{ Queued, Running, Reconciling, Succeeded, Failed uint64 }

type jobObservation struct {
	configured, valid bool
	at                time.Time
	counts            JobCounts
}

// ObserveJobs is called by a controller publisher, never by a scrape. An
// invalid sample keeps only the last successful timestamp for diagnosis.
func (s *Store) ObserveJobs(at time.Time, counts JobCounts, observed bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	const maxStoredJobs = 4096
	old := s.state.jobObservation.at
	if !observed || !at.After(time.Unix(0, 0)) || !at.After(old) || counts.Queued > maxStoredJobs || counts.Running > maxStoredJobs || counts.Reconciling > maxStoredJobs || counts.Succeeded > maxStoredJobs || counts.Failed > maxStoredJobs || counts.Queued+counts.Running+counts.Reconciling+counts.Succeeded+counts.Failed > maxStoredJobs {
		s.state.jobObservation = jobObservation{configured: true, at: old}
		return
	}
	s.state.jobObservation = jobObservation{configured: true, valid: true, at: at, counts: counts}
}
