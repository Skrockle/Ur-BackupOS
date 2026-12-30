package storageprov

import (
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
)

// Pool geometry (docs/architecture/2026-12-30-pool-geometry.md). The engine
// splits a pool into groups (erasure sets) of equal width. Every object lives
// in one group, so failures count per group, never for the whole pool. Width
// and parity are fixed once the engine has started on the disks.

const (
	// PoolSlots is the width of the standard pool, and the shape of every pool
	// recorded without a layout.
	PoolSlots = 8

	// MaxPoolDisks bounds input sizes and slot names. It is no statement about
	// what the engine or the hardware can carry.
	MaxPoolDisks = 1024

	minWidth = 3
	maxWidth = 16 // largest erasure set of the engine
)

// Layout is the shape of a pool. Slots s0..s(Width-1) are the first group, the
// next Width slots the second, and so on.
type Layout struct {
	Width  int `json:"width"`  // disks per group
	Parity int `json:"parity"` // disks per group that may fail without data loss
	Groups int `json:"groups"`
}

// StandardLayout is eight disks with EC:2.
func StandardLayout() Layout { return Layout{Width: PoolSlots, Parity: 2, Groups: 1} }

// Check refuses every shape the engine does not start with.
func (l Layout) Check() error {
	switch {
	case l.Width < minWidth || l.Width > maxWidth:
		return fmt.Errorf("a group needs %d to %d disks", minWidth, maxWidth)
	case l.Parity < 1 || l.Parity > l.Width/2:
		return errors.New("parity must be at least one disk and at most half of a group")
	case l.Groups < 1 || l.Groups > MaxPoolDisks/l.Width:
		return errors.New("number of groups is invalid")
	}
	return nil
}

// Disks is the number of data slots; reserve disks are not part of it.
func (l Layout) Disks() int { return l.Width * l.Groups }

// MinGroupDisks is what one group needs to start and to write. With half of
// the disks as parity the engine wants one more than it needs for reading.
func (l Layout) MinGroupDisks() int {
	n := l.Width - l.Parity
	if 2*l.Parity == l.Width {
		n++
	}
	return n
}

// Usable is the capacity before file system overhead. Objects spread evenly
// over all groups and disks, so the smallest disk of the pool counts for all.
func (l Layout) Usable(smallest uint64) uint64 {
	return smallest * uint64(l.Width-l.Parity) * uint64(l.Groups)
}

// SlotNames lists the slots in the order of the groups.
func (l Layout) SlotNames() []string {
	names := make([]string, l.Disks())
	for i := range names {
		names[i] = "s" + strconv.Itoa(i)
	}
	return names
}

// spares says per group how many more disks may fail before the engine stops
// writing; negative means the group has too few disks already.
func (l Layout) spares(present func(slot string) bool) []int {
	out := make([]int, l.Groups)
	for i, slot := range l.SlotNames() {
		if i%l.Width == 0 {
			out[i/l.Width] = -l.MinGroupDisks()
		}
		if present(slot) {
			out[i/l.Width]++
		}
	}
	return out
}

// EngineEnv are the settings that make the engine use exactly this shape.
func (l Layout) EngineEnv() []string {
	return []string{
		"RUSTFS_STORAGE_CLASS_STANDARD=EC:" + strconv.Itoa(l.Parity),
		"RUSTFS_ERASURE_SET_DRIVE_COUNT=" + strconv.Itoa(l.Width),
	}
}

// EnginePaths are the slot directories in the order in which the engine cuts
// them into groups.
func (l Layout) EnginePaths(mountRoot string) []string {
	paths := l.SlotNames()
	for i := range paths {
		paths[i] = filepath.Join(mountRoot, paths[i])
	}
	return paths
}

// Tier names a suggestion.
type Tier string

const (
	TierSpace      Tier = "space"      // "Mehr Platz"
	TierBalanced   Tier = "balanced"   // "Ausgewogen"
	TierProtection Tier = "protection" // "Mehr Schutz"
)

// Suggestion is one sensible way to use a number of disks.
type Suggestion struct {
	Tier        Tier   `json:"tier"`
	Layout      Layout `json:"layout"`
	Reserve     int    `json:"reserve"` // disks left outside the groups
	Recommended bool   `json:"recommended"`
}

// suggestedParity per width: space, balanced, protection; 0 is not offered.
// Half of a group is offered only for four disks, where nothing else survives
// two failures: it needs one disk more to start and to write.
var suggestedParity = [maxWidth + 1][3]int{
	3: {0, 1, 0}, 4: {1, 0, 2}, 5: {1, 2, 0}, 6: {1, 2, 0},
	7: {1, 2, 3}, 8: {1, 2, 3}, 9: {1, 2, 3}, 10: {2, 3, 4},
	11: {2, 3, 4}, 12: {2, 3, 4}, 13: {2, 3, 5}, 14: {2, 4, 5},
	15: {2, 4, 6}, 16: {2, 4, 6},
}

// Suggest returns the named layouts for a number of disks, none below three.
// Up to 16 disks form one group. More are cut into groups of at least eight so
// that as few disks as possible are left over, then as wide as possible.
func Suggest(disks int) []Suggestion {
	if disks < minWidth || disks > MaxPoolDisks {
		return nil
	}
	width := disks
	if disks > maxWidth {
		width = maxWidth
		for w := maxWidth - 1; w >= PoolSlots; w-- {
			if disks%w < disks%width {
				width = w
			}
		}
	}
	var out []Suggestion
	for i, tier := range []Tier{TierSpace, TierBalanced, TierProtection} {
		parity := suggestedParity[width][i]
		if parity == 0 {
			continue
		}
		if disks > maxWidth && parity < 2 {
			parity = 2 // one disk is too little for a pool of many
			if parity == suggestedParity[width][1] {
				continue
			}
		}
		l := Layout{Width: width, Parity: parity, Groups: disks / width}
		out = append(out, Suggestion{Tier: tier, Layout: l, Reserve: disks - l.Disks(), Recommended: tier == TierBalanced || width == 4 && tier == TierProtection})
	}
	return out
}
