// Package monitoring exposes bounded read-only views of controller state.
// A metric is a report, never proof that a backend committed or restored data.
package monitoring

import (
	"errors"
	"slices"
	"sync"
	"time"
)

const (
	maxPolicies = 256
	maxTargets  = 256
	maxPairs    = 1024
	maxSeries   = 20000
)

type Policy struct {
	ID                               string
	LastBackupSuccess, LastAgentSeen time.Time
}

type CheckKind string

const (
	Structure CheckKind = "structure"
	Content   CheckKind = "content"
)

type Check struct {
	Kind        CheckKind
	LastSuccess time.Time
}

type TargetKind string

const (
	Local TargetKind = "local"
	USB   TargetKind = "usb"
	S3    TargetKind = "s3"
)

type Target struct {
	ID     string
	Kind   TargetKind
	Checks []Check
}

type PointState struct {
	PolicyID, TargetID                                                string
	RecoveryPoint, LastArchiveSuccess, OldestPending, LastRestoreTest time.Time
	RPOTarget                                                         time.Duration
	PendingPoints                                                     uint64
}

type Snapshot struct {
	ObservedAt              time.Time
	Valid                   bool
	Policies                []Policy
	Targets                 []Target
	Points                  []PointState
	JobsRunning, JobsFailed uint64
	jobObservation          jobObservation
}

// SnapshotSource must return promptly and own the returned slices. Implementations
// must not perform I/O or mutate those slices while they are being collected.
type SnapshotSource interface{ Snapshot() Snapshot }

type Store struct {
	mu    sync.RWMutex
	state Snapshot
}

func NewStore() *Store { return &Store{} }

// Publish fails closed: invalid updates erase business values but preserve the
// last successful observation time. Callers must not mutate input concurrently.
func (s *Store) Publish(next Snapshot) error {
	err := validateSnapshot(next)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		s.state = Snapshot{ObservedAt: s.state.ObservedAt, jobObservation: s.state.jobObservation}
		return err
	}
	next.jobObservation = s.state.jobObservation
	s.state = cloneSnapshot(next)
	return nil
}

func (s *Store) Snapshot() Snapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneSnapshot(s.state)
}

func cloneSnapshot(s Snapshot) Snapshot {
	s.Policies = slices.Clone(s.Policies)
	s.Targets = slices.Clone(s.Targets)
	for i := range s.Targets {
		s.Targets[i].Checks = slices.Clone(s.Targets[i].Checks)
	}
	s.Points = slices.Clone(s.Points)
	return s
}

func validID(id string) bool {
	if len(id) < 1 || len(id) > 64 {
		return false
	}
	for i, ch := range []byte(id) {
		if (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') {
			continue
		}
		if i == 0 || (ch != '_' && ch != '-') {
			return false
		}
	}
	return true
}

func validTime(value, observed time.Time) bool {
	return value.IsZero() || (value.After(time.Unix(0, 0)) && !value.After(observed))
}

func validateSnapshot(s Snapshot) error {
	// Check counts before walking/copying untrusted slices or allocating maps.
	if !s.Valid || !s.ObservedAt.After(time.Unix(0, 0)) {
		return errors.New("invalid snapshot observation")
	}
	if len(s.Policies) > maxPolicies || len(s.Targets) > maxTargets || len(s.Points) > maxPairs {
		return errors.New("snapshot object limit exceeded")
	}
	policies := make(map[string]bool, len(s.Policies))
	for _, p := range s.Policies {
		if !validID(p.ID) || policies[p.ID] || !validTime(p.LastBackupSuccess, s.ObservedAt) || !validTime(p.LastAgentSeen, s.ObservedAt) {
			return errors.New("invalid snapshot policy")
		}
		policies[p.ID] = true
	}
	targets := make(map[string]TargetKind, len(s.Targets))
	for _, target := range s.Targets {
		if !validID(target.ID) || targets[target.ID] != "" || (target.Kind != Local && target.Kind != USB && target.Kind != S3) || len(target.Checks) != 2 {
			return errors.New("invalid snapshot target")
		}
		checks := make(map[CheckKind]bool, 2)
		for _, c := range target.Checks {
			if (c.Kind != Structure && c.Kind != Content) || checks[c.Kind] || !validTime(c.LastSuccess, s.ObservedAt) {
				return errors.New("invalid snapshot check")
			}
			checks[c.Kind] = true
		}
		targets[target.ID] = target.Kind
	}
	series := 4 + 2*len(s.Policies) + 2*len(s.Targets)
	pairs := make(map[[2]string]bool, len(s.Points))
	for _, p := range s.Points {
		if !validID(p.PolicyID) || !validID(p.TargetID) {
			return errors.New("invalid snapshot pair identifier")
		}
		key := [2]string{p.PolicyID, p.TargetID}
		kind := targets[p.TargetID]
		if !policies[p.PolicyID] || kind == "" || pairs[key] || p.RPOTarget <= 0 {
			return errors.New("invalid snapshot policy-target pair")
		}
		if !validTime(p.RecoveryPoint, s.ObservedAt) || !validTime(p.LastArchiveSuccess, s.ObservedAt) || !validTime(p.OldestPending, s.ObservedAt) || !validTime(p.LastRestoreTest, s.ObservedAt) {
			return errors.New("invalid snapshot point time")
		}
		if (p.PendingPoints == 0) != p.OldestPending.IsZero() || (kind == Local && (p.PendingPoints != 0 || !p.LastArchiveSuccess.IsZero())) {
			return errors.New("inconsistent snapshot archive state")
		}
		pairs[key] = true
		series += 3
		if kind != Local {
			series += 3
		}
	}
	if series > maxSeries {
		return errors.New("snapshot series limit exceeded")
	}
	return nil
}
