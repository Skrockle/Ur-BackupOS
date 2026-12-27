package state

import (
	"context"
	"errors"
)

// ErrRevoked ends the work of an identity that lost its access.
var ErrRevoked = errors.New("identity revoked")

// UntilRevoked returns a context that ends as soon as the revocation of this
// identity is stored. It covers work that is already running; the caller asks
// for the identity once more after this call, or a revocation just before it
// would be missed. The returned function ends the watch.
func (s *Store) UntilRevoked(ctx context.Context, id string) (context.Context, func()) {
	ctx, cancel := context.WithCancelCause(ctx)
	key := &cancel
	s.watchMu.Lock()
	defer s.watchMu.Unlock()
	if s.watching == nil {
		s.watching = map[string]map[*context.CancelCauseFunc]bool{}
	}
	if s.watching[id] == nil {
		s.watching[id] = map[*context.CancelCauseFunc]bool{}
	}
	s.watching[id][key] = true
	return ctx, func() {
		s.watchMu.Lock()
		delete(s.watching[id], key)
		if len(s.watching[id]) == 0 {
			delete(s.watching, id)
		}
		s.watchMu.Unlock()
		cancel(nil)
	}
}

// endRevoked runs after the revocations of a transaction are durable.
func (s *Store) endRevoked() {
	if len(s.revoking) == 0 {
		return
	}
	s.watchMu.Lock()
	defer s.watchMu.Unlock()
	for _, id := range s.revoking {
		for cancel := range s.watching[id] {
			(*cancel)(ErrRevoked)
		}
	}
	s.revoking = nil
}
