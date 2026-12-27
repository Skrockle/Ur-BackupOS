package storageprov

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"time"
)

// Start with missing disks
// (docs/architecture/2026-12-27-pool-degraded-start.md). RustFS writes into
// every directory it is given before it looks at the format, so an empty mount
// directory of a missing disk would receive data on the system disk. A missing
// slot therefore gets a placeholder that nothing can write to, and the engine
// starts only when every slot is either a mounted disk or such a placeholder.

// PoolMinSlots is the number of real slots the engine needs to read and to
// write with EC:2 over eight disks.
const PoolMinSlots = PoolSlots - 2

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

// CheckSlots decides whether the engine may start on the eight slots below
// mountRoot. It returns the slots without a disk. Any other state of a slot,
// above all a bare directory on the system disk, is an error.
func CheckSlots(sys SlotSystem, mountRoot string) ([]string, error) {
	if !filepath.IsAbs(mountRoot) || filepath.Clean(mountRoot) != mountRoot {
		return nil, errors.New("mount root must be a clean absolute path")
	}
	var missing []string
	devs := map[uint64]string{}
	for i := 0; i < PoolSlots; i++ {
		slot := fmt.Sprintf("s%d", i)
		f, err := sys.Facts(filepath.Join(mountRoot, slot))
		if err != nil {
			return nil, fmt.Errorf("slot %s cannot be checked", slot)
		}
		switch {
		case f.isDisk():
			if other, ok := devs[f.Dev]; ok {
				return nil, fmt.Errorf("slots %s and %s are the same volume", other, slot)
			}
			devs[f.Dev] = slot
		case f.isPlaceholder():
			missing = append(missing, slot)
		default:
			return nil, fmt.Errorf("slot %s is neither a mounted disk nor a protected placeholder", slot)
		}
	}
	if len(devs) < PoolMinSlots {
		return missing, fmt.Errorf("only %d of %d disks are mounted, at least %d are needed", len(devs), PoolSlots, PoolMinSlots)
	}
	return missing, nil
}

// PoolStart holds the waiting times of StartPool.
type PoolStart struct {
	Grace time.Duration // how long a missing disk may still appear
	Step  time.Duration // time between two attempts
}

// StartPool opens the pool like OpenPool. When disks are missing it waits for
// them up to Grace, then protects the empty places and reports Degraded if the
// remaining disks suffice. Only a disk that is not there at all counts as
// missing: a missing key, a failing unlock or mount, or a disk in use elsewhere
// keeps the pool closed. The error stays non-nil while any slot is not open, so
// the caller tries again; a returned disk is mounted over its placeholder.
func StartPool(ctx context.Context, r Runner, sys SlotSystem, file, keyDir, mountRoot string, w PoolStart) (OpenPoolResult, error) {
	deadline := time.Now().Add(w.Grace)
	for {
		res, err := OpenPool(ctx, r, file, keyDir, mountRoot)
		open := len(res.Opened) + len(res.Present)
		if err == nil || len(res.Missing) == 0 || len(res.Missing) != len(res.Failed) || open < PoolMinSlots || open+len(res.Missing) != PoolSlots {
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
		if _, cerr := CheckSlots(sys, mountRoot); cerr != nil {
			return res, fmt.Errorf("%w; %w", err, cerr)
		}
		res.Degraded = true
		return res, err
	}
}
