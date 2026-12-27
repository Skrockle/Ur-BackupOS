package restic

import (
	"context"

	"ur-backupos/internal/state"
)

// startupPoints is the native inventory of the restore-only repositories
// during one Recover call. Every finished restore is still checked on its own,
// but against one reading per repository: the duration of a start must not
// grow with the number of past restores. It is never kept beyond Recover and
// never used for a claimed execution.
type startupPoints struct {
	read func(context.Context, state.Claim, Binding) (startupInventory, error)
	seen map[string]startupInventory
}

type startupInventory struct {
	points []Snapshot
	raw    map[string]string
}

func (a *Adapter) newStartupPoints() *startupPoints {
	return &startupPoints{seen: map[string]startupInventory{}, read: func(ctx context.Context, c state.Claim, b Binding) (startupInventory, error) {
		var found startupInventory
		err := a.withRecoveryPassword(ctx, c, b, func(password []byte, creds *s3Credentials) error {
			var err error
			if found.points, err = a.nativeInventory(ctx, b, password, creds); err != nil {
				return err
			}
			found.raw, err = a.rawDigestsFor(ctx, b, password, creds)
			return err
		})
		return found, err
	}}
}

// inventory reads a repository once. A failed reading is not remembered.
func (s *startupPoints) inventory(ctx context.Context, c state.Claim, b Binding) (startupInventory, error) {
	if s == nil || !b.RestoreOnly || c.Token != "" || c.PolicyID != b.PolicyID {
		return startupInventory{}, ErrUnavailable
	}
	if found, ok := s.seen[b.PolicyID]; ok {
		return found, nil
	}
	found, err := s.read(ctx, c, b)
	if err != nil {
		return startupInventory{}, err
	}
	s.seen[b.PolicyID] = found
	return found, nil
}

// evidenceDigests returns the current raw digests for checking stored records.
func (a *Adapter) evidenceDigests(ctx context.Context, c state.Claim, b Binding, startup *startupPoints) (map[string]string, error) {
	if startup == nil || !b.RestoreOnly || c.Token != "" {
		return a.rawDigests(ctx, b)
	}
	found, err := startup.inventory(ctx, c, b)
	return found.raw, err
}
