package configbackup

import (
	"regexp"
	"slices"
	"time"
)

// Copies are made without anyone asking: some on the system disk, some in the
// pool. They leave out the rescue bundle, so only a device that has its pool
// already can take one back.
const (
	CopyRequestFile = "copy-request.json"
	CopyStatusFile  = "copy-status.json"
	CopySnapshot    = "copy-state"
	CopyDirectory   = "copies"
	PoolBucket      = "ubos-config"

	// ActionMake makes a copy and brings it to the pool, ActionPush only the
	// second, ActionList changes nothing.
	ActionMake = "make"
	ActionPush = "push"
	ActionList = "list"

	recentCopies = 10
	poolDays     = 30
	// What all copies in one place may take. A copy is about a third of the
	// state database plus 6 MiB for each launcher: 45 MiB after ten years with
	// eight computers. Both limits still hold the full number of
	// copies of a database of 240 MiB.
	maxOnDevice = 1 << 30
	maxInPool   = 4 << 30
)

type CopyRequest struct {
	Action string    `json:"action"`
	At     time.Time `json:"at"`
	// KeepOut leaves the pool alone: its last space belongs to the backups.
	KeepOut bool `json:"keep_out,omitempty"`
}

// Copy is one stored copy. Its name is the time it was made.
type Copy struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

// CopyStatus is the answer. Reason: space | content | recipient | request.
// PoolReason: none (no pool here) | disk (a missing disk) | full |
// unreachable.
type CopyStatus struct {
	Action     string    `json:"action"`
	State      string    `json:"state"`
	Reason     string    `json:"reason,omitempty"`
	Asked      time.Time `json:"asked"`
	At         time.Time `json:"at"`
	Local      []Copy    `json:"local"`
	Pool       []Copy    `json:"pool"`
	PoolReason string    `json:"pool_reason,omitempty"`
}

const copyLayout = "20060102T150405Z"

var copyName = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}Z\.age$`)

func CopyName(at time.Time) string { return at.UTC().Format(copyLayout) + ".age" }

// CopyTime is when a copy was made; false for any other name.
func CopyTime(name string) (time.Time, bool) {
	if !copyName.MatchString(name) {
		return time.Time{}, false
	}
	at, err := time.Parse(copyLayout+".age", name)
	return at, err == nil
}

// Surplus names the copies that may go: all but the ten newest and, in the
// pool, the last one of each of thirty days. Together they stay below
// the limit of their place; the newest is never named.
func Surplus(copies []Copy, inPool bool) (out []string) {
	names, size := make([]string, 0, len(copies)), map[string]int64{}
	for _, c := range copies {
		if _, ok := CopyTime(c.Name); ok {
			names = append(names, c.Name)
			size[c.Name] = max(c.Size, 0)
		}
	}
	slices.Sort(names)
	slices.Reverse(names)
	limit := int64(maxOnDevice)
	if inPool {
		limit = maxInPool
	}
	days, total := map[string]bool{}, int64(0)
	for i, name := range names {
		day := name[:8]
		first := !days[day]
		days[day] = true
		wanted := i < recentCopies || inPool && first && len(days) <= poolDays
		if wanted && (i == 0 || total+size[name] <= limit) {
			total += size[name]
			continue
		}
		out = append(out, name)
	}
	return out
}
