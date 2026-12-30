package storageprov

import (
	"cmp"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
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

	// MaxPoolRequest bounds the request file of the pool helper: every slot and
	// reserve disk of the largest pool with the longest serial number.
	MaxPoolRequest = 128 << 10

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

// Offer is everything a number of disks can become: the group widths to choose
// from and, for one of them, every parity level.
type Offer struct {
	Raw    uint64  // all chosen disks together
	Widths []int   // possible group widths, the widest first
	Auto   int     // the width used when nothing is chosen
	Width  int     // the width of Levels
	Levels []Level // EC:1 up to half of a group
}

// Level is one parity level of an Offer.
type Level struct {
	Layout  Layout
	Slots   []int  // indexes of the sizes in slot order
	Reserve []int  // indexes of the disks left outside the groups
	Usable  uint64 // before file system overhead
	Unused  uint64 // of larger disks, because the smallest of the pool counts for all

	Preselected bool
	// OneFailure: a pool of several groups in which one group loses data as
	// soon as two of its disks fail.
	OneFailure bool
	// Half: the group needs one disk more to start and to write than to read.
	Half bool
}

// Share is the usable part of the chosen disks in percent.
func (o Offer) Share(l Level) float64 {
	if o.Raw == 0 {
		return 0
	}
	return float64(l.Usable) / float64(o.Raw) * 100
}

// Levels says what disks of these sizes can become. Up to 16 disks form one
// group. More are cut into groups of at least eight; a width is offered when it
// leaves fewer than eight disks over and no wider one gives as many groups. The
// automatic width leaves the fewest disks over, then is the widest. A width
// that is not possible (0, or one of an earlier selection) means the automatic
// one. Without at least three disks there is no level.
func Levels(sizes []uint64, width int) Offer {
	n := len(sizes)
	var o Offer
	for _, size := range sizes {
		o.Raw += size
	}
	if n < minWidth || n > MaxPoolDisks {
		return o
	}
	if n <= maxWidth {
		o.Widths = []int{n}
	} else {
		groups := 0
		for w := maxWidth; w >= PoolSlots; w-- {
			if n%w < PoolSlots && n/w != groups {
				o.Widths = append(o.Widths, w)
			}
			groups = n / w
		}
	}
	o.Auto = o.Widths[0]
	for _, w := range o.Widths {
		if n%w < n%o.Auto {
			o.Auto = w
		}
		if w == width {
			o.Width = w
		}
	}
	if o.Width == 0 {
		o.Width = o.Auto
	}
	slots, reserve := arrange(sizes, n%o.Width)
	smallest, pool := sizes[slots[0]], uint64(0)
	for _, i := range slots {
		smallest, pool = min(smallest, sizes[i]), pool+sizes[i]
	}
	for parity := 1; parity <= o.Width/2; parity++ {
		l := Layout{Width: o.Width, Parity: parity, Groups: n / o.Width}
		o.Levels = append(o.Levels, Level{
			Layout: l, Slots: slots, Reserve: reserve,
			Usable: l.Usable(smallest), Unused: pool - smallest*uint64(len(slots)),
			Preselected: parity == defaultParity(o.Width),
			OneFailure:  parity == 1 && l.Groups > 1,
			Half:        2*parity == o.Width,
		})
	}
	return o
}

// defaultParity grows with the width: a wide group has more disks that can fail
// while one is being replaced.
func defaultParity(width int) int {
	switch {
	case width == 3:
		return 1 // nothing else is possible
	case width < 10:
		return 2
	case width < 14:
		return 3
	}
	return 4
}

// arrange keeps the given order and leaves out the largest disks as reserve:
// only they can replace every disk of the pool. Of equal ones the last are taken.
func arrange(sizes []uint64, reserves int) (slots, reserve []int) {
	order := make([]int, len(sizes))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(sizes[a], sizes[b]) })
	cut := len(order) - reserves
	slots, reserve = order[:cut:cut], order[cut:]
	slices.Sort(slots)
	slices.Sort(reserve)
	return slots, reserve
}
