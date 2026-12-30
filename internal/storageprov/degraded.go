package storageprov

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"time"
)

// Start with missing disks
// (docs/architecture/2026-12-27-pool-degraded-start.md). RustFS writes into
// every directory it is given before it looks at the format, so an empty mount
// directory of a missing disk would receive data on the system disk. A missing
// slot therefore gets a placeholder that nothing can write to, and the engine
// starts only when every slot is either a mounted disk or such a placeholder.

// SlotFacts is what the running system says about one slot directory.
type SlotFacts struct {
	Mounted   bool   // the directory is the root of its own mount
	Dev       uint64 // device number of the mounted filesystem
	FS        string // "xfs", "tmpfs" or "other"
	Immutable bool   // immutable flag on the root directory
	Empty     bool   // no entries (only determined for tmpfs)
}

// SlotSystem observes slot directories and places placeholders.
type SlotSystem interface {
	Facts(path string) (SlotFacts, error)
	// Placeholder mounts an empty, immutable tmpfs on path.
	Placeholder(ctx context.Context, r Runner, path string) error
}

func (f SlotFacts) isDisk() bool { return f.Mounted && f.FS == "xfs" }
func (f SlotFacts) isPlaceholder() bool {
	return f.Mounted && f.FS == "tmpfs" && f.Immutable && f.Empty
}

// CheckSlots decides whether the engine may start on the slots of layout
// below mountRoot. Every group needs enough disks of its own. It returns the slots without a disk. Any other state of a slot,
// above all a bare directory on the system disk, is an error.
func CheckSlots(sys SlotSystem, layout Layout, mountRoot string) ([]string, error) {
	if err := layout.Check(); err != nil {
		return nil, err
	}
	if !filepath.IsAbs(mountRoot) || filepath.Clean(mountRoot) != mountRoot {
		return nil, errors.New("mount root must be a clean absolute path")
	}
	var missing []string
	devs, mounted := map[uint64]string{}, map[string]bool{}
	for _, slot := range layout.SlotNames() {
		f, err := sys.Facts(filepath.Join(mountRoot, slot))
		if err != nil {
			return nil, fmt.Errorf("slot %s cannot be checked", slot)
		}
		switch {
		case f.isDisk():
			if other, ok := devs[f.Dev]; ok {
				return nil, fmt.Errorf("slots %s and %s are the same volume", other, slot)
			}
			devs[f.Dev], mounted[slot] = slot, true
		case f.isPlaceholder():
			missing = append(missing, slot)
		default:
			return nil, fmt.Errorf("slot %s is neither a mounted disk nor a protected placeholder", slot)
		}
	}
	return missing, layout.enough(mounted)
}

// enough names the first group with too few disks to start.
func (l Layout) enough(mounted map[string]bool) error {
	for g, spare := range l.spares(func(slot string) bool { return mounted[slot] }) {
		if spare < 0 {
			need := l.MinGroupDisks()
			return fmt.Errorf("group %d (s%d to s%d) has only %d of %d disks, at least %d are needed", g+1, g*l.Width, (g+1)*l.Width-1, need+spare, l.Width, need)
		}
	}
	return nil
}

// PoolStart holds the waiting times of StartPool.
type PoolStart struct {
	Grace time.Duration // how long a missing disk may still appear
	Step  time.Duration // time between two attempts
}

// StartPool opens the pool like OpenPool. When disks are missing it waits for
// them up to Grace, then protects the empty places and reports Degraded if the
// remaining disks suffice in every group. Only a disk that is not there at all counts as
// missing: a missing key, a failing unlock or mount, or a disk in use elsewhere
// keeps the pool closed. The error stays non-nil while any slot is not open, so
// the caller tries again; a returned disk is mounted over its placeholder.
func StartPool(ctx context.Context, r Runner, sys SlotSystem, file, keyDir, mountRoot string, w PoolStart) (OpenPoolResult, error) {
	pool, err := ReadPool(file)
	if err != nil {
		return OpenPoolResult{Failed: map[string]string{}}, err
	}
	deadline := time.Now().Add(w.Grace)
	for {
		res, err := openSlots(ctx, r, pool.Slots, keyDir, mountRoot)
		open := map[string]bool{}
		for _, slot := range append(slices.Clone(res.Opened), res.Present...) {
			open[slot] = true
		}
		if err == nil || len(res.Missing) == 0 || len(res.Missing) != len(res.Failed) || pool.Layout.enough(open) != nil || len(open)+len(res.Missing) != pool.Layout.Disks() {
			return res, err
		}
		waiting := false
		for _, slot := range res.Missing {
			f, ferr := sys.Facts(filepath.Join(mountRoot, slot))
			if ferr != nil || !f.isPlaceholder() {
				waiting = true
			}
		}
		if waiting && time.Now().Before(deadline) {
			select {
			case <-ctx.Done():
				return res, ctx.Err()
			case <-time.After(w.Step):
			}
			continue
		}
		for _, slot := range res.Missing {
			path := filepath.Join(mountRoot, slot)
			f, ferr := sys.Facts(path)
			if ferr == nil && f.isPlaceholder() {
				continue
			}
			if ferr == nil && f.isDisk() {
				// The disk vanished under its mount; the engine sees I/O errors
				// there and nothing reaches the system disk.
				continue
			}
			if perr := sys.Placeholder(ctx, r, path); perr != nil {
				return res, fmt.Errorf("%w; placeholder for %s: %w", err, slot, perr)
			}
		}
		if _, cerr := CheckSlots(sys, pool.Layout, mountRoot); cerr != nil {
			return res, fmt.Errorf("%w; %w", err, cerr)
		}
		res.Degraded = true
		return res, err
	}
}
