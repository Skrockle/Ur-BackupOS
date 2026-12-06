package restic

import (
	"context"
	"errors"

	"ur-backupos/internal/jobs"
)

// stageError names the restore step that failed (#104). It wraps the
// original sentinel, so errors.Is and every existing decision stay the same;
// only the bounded stage and class become visible to the runner.
type stageError struct {
	stage string
	err   error
}

func (e *stageError) Error() string { return e.stage + ": " + e.err.Error() }
func (e *stageError) Unwrap() error { return e.err }
func (e *stageError) FailureStage() string {
	return e.stage
}
func (e *stageError) FailureClass() string {
	switch {
	case errors.Is(e.err, jobs.ErrAdapterFenced):
		return "fenced"
	case errors.Is(e.err, context.Canceled), errors.Is(e.err, context.DeadlineExceeded):
		return "canceled"
	case errors.Is(e.err, ErrUncertain):
		return "uncertain"
	case errors.Is(e.err, ErrUnavailable):
		return "unavailable"
	case errors.Is(e.err, ErrIdentity):
		return "identity"
	}
	return "other"
}

var _ jobs.FailureCause = (*stageError)(nil)

func atStage(stage string, err error) error {
	if err == nil {
		return nil
	}
	return &stageError{stage: stage, err: err}
}
