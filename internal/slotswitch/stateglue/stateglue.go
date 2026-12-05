// Package stateglue connects the slot-switch machine to the management state:
// the durable intake gate and the verified state snapshot. The caller keeps the
// controller stopped while Backup and Restore run (they take the state lock).
package stateglue

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"ur-backupos/internal/slotswitch"
	"ur-backupos/internal/state"
)

var (
	_ slotswitch.Gate        = Gate{}
	_ slotswitch.StateBackup = Snapshots{}
)

// Gate is the file-based intake gate of one state directory. Active reports the
// number of executions still running (typically asked of the controller).
type Gate struct {
	StateDir string
	Active   func(context.Context) (int, error)
	Poll     time.Duration
}

func (g Gate) Close(context.Context) error { return state.CloseIntake(g.StateDir) }
func (g Gate) Open(context.Context) error  { return state.OpenIntake(g.StateDir) }

// Drained waits until no execution is active or the context ends.
func (g Gate) Drained(ctx context.Context) error {
	if g.Active == nil {
		return errors.New("stateglue: no way to count active executions")
	}
	poll := g.Poll
	if poll <= 0 {
		poll = 2 * time.Second
	}
	for {
		n, err := g.Active(ctx)
		if err != nil {
			return err
		}
		if n == 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("executions still active (%d): %w", n, ctx.Err())
		case <-time.After(poll):
		}
	}
}

var snapshotName = regexp.MustCompile(`^snap-[0-9]{1,20}$`)

// Snapshots keeps verified state snapshots below Dir.
type Snapshots struct {
	StateDir string
	Dir      string
	Now      func() time.Time
}

// Backup takes a verified snapshot of the state (controller must be stopped)
// and returns its reference, the snapshot directory name below Dir.
func (s Snapshots) Backup(ctx context.Context) (string, error) {
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	// Restore refuses a snapshot inside the state directory, so refuse it already
	// here instead of at rollback time with intake closed.
	stateDir, serr := filepath.EvalSymlinks(filepath.Clean(s.StateDir))
	snapDir, derr := filepath.EvalSymlinks(filepath.Clean(s.Dir))
	if serr != nil || derr != nil {
		return "", errors.New("stateglue: state and snapshot directories must exist")
	}
	if rel, err := filepath.Rel(stateDir, snapDir); err != nil || rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))) {
		return "", errors.New("stateglue: snapshot directory must be outside the state directory")
	}
	ref := fmt.Sprintf("snap-%d", now().UnixNano())
	store, err := state.Open(ctx, s.StateDir)
	if err != nil {
		return "", err
	}
	berr := store.Backup(ctx, filepath.Join(s.Dir, ref))
	cerr := store.Close()
	if err = errors.Join(berr, cerr); err != nil {
		return "", err
	}
	return ref, nil
}

func (s Snapshots) path(ref string) (string, error) {
	if !snapshotName.MatchString(ref) {
		return "", errors.New("stateglue: invalid snapshot reference")
	}
	return filepath.Join(s.Dir, ref), nil
}

// Verify re-checks the snapshot read-only.
func (s Snapshots) Verify(ctx context.Context, ref string) error {
	p, err := s.path(ref)
	if err != nil {
		return err
	}
	_, err = state.VerifySnapshot(ctx, p)
	return err
}

// Restore puts the snapshot back as the state (controller must be stopped). The
// snapshot's own schema version is used, so an older slot gets its own schema.
func (s Snapshots) Restore(ctx context.Context, ref string) error {
	p, err := s.path(ref)
	if err != nil {
		return err
	}
	schema, err := state.VerifySnapshot(ctx, p)
	if err != nil {
		return err
	}
	return state.RestoreSnapshot(ctx, s.StateDir, p, schema)
}
