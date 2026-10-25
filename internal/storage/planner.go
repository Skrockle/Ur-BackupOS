// Package storage produces capacity previews without accessing block devices.
package storage

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
)

var (
	ErrInventoryLimit    = errors.New("capacity preview supports at most 128 physical disks")
	ErrInvalidDisk       = errors.New("invalid or ambiguous disk inventory")
	ErrInsufficientDisks = errors.New("initial RAID6 pool requires at least four physical disks")
	ErrCapacityOverflow  = errors.New("total disk capacity exceeds uint64")
)

// Disk represents one canonical physical disk, after headers and alignment reserves.
// A future inventory adapter must resolve aliases before supplying PhysicalID.
type Disk struct {
	ID          string `json:"id"`
	PhysicalID  string `json:"physical_id"`
	UsableBytes uint64 `json:"usable_bytes"`
}

type Group struct {
	MemberIDs   []string `json:"member_ids"`
	OffsetBytes uint64   `json:"offset_bytes"`
	MemberBytes uint64   `json:"member_bytes"`
	UsableBytes uint64   `json:"usable_bytes"`
}

type ReservedExtent struct {
	DiskID      string `json:"disk_id"`
	OffsetBytes uint64 `json:"offset_bytes"`
	Bytes       uint64 `json:"bytes"`
}

type Plan struct {
	Groups        []Group          `json:"groups"`
	Reserved      []ReservedExtent `json:"reserved"`
	RawBytes      uint64           `json:"raw_bytes"`
	UsableBytes   uint64           `json:"usable_bytes"`
	ParityBytes   uint64           `json:"parity_bytes"`
	ReservedBytes uint64           `json:"reserved_bytes"`
}

// BuildPlan divides usable extents into RAID6 capacity layers and reserved space.
// It does not calculate filesystem capacity, align partitions or execute this plan.
func BuildPlan(disks []Disk) (Plan, error) {
	if len(disks) > 128 {
		return Plan{}, ErrInventoryLimit
	}
	if len(disks) < 4 {
		return Plan{}, ErrInsufficientDisks
	}
	ordered := append([]Disk(nil), disks...)
	ids := make(map[string]bool, len(disks))
	physical := make(map[string]bool, len(disks))
	levels := make([]uint64, 0, len(disks))
	var plan Plan
	for _, disk := range ordered {
		if len(disk.ID) > 256 || len(disk.PhysicalID) > 256 || strings.TrimSpace(disk.ID) == "" || strings.TrimSpace(disk.PhysicalID) == "" || disk.UsableBytes == 0 || ids[disk.ID] || physical[disk.PhysicalID] {
			return Plan{}, fmt.Errorf("%w: %q", ErrInvalidDisk, disk.ID)
		}
		ids[disk.ID] = true
		physical[disk.PhysicalID] = true
		if disk.UsableBytes > math.MaxUint64-plan.RawBytes {
			return Plan{}, ErrCapacityOverflow
		}
		plan.RawBytes += disk.UsableBytes
		levels = append(levels, disk.UsableBytes)
	}
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].ID < ordered[j].ID })
	sort.Slice(levels, func(i, j int) bool { return levels[i] < levels[j] })
	var previous uint64
	for _, end := range levels {
		if end == previous {
			continue
		}
		width := end - previous
		var members []string
		for _, disk := range ordered {
			if disk.UsableBytes >= end {
				members = append(members, disk.ID)
			}
		}
		if len(members) >= 4 {
			// Both products are bounded by RawBytes, whose sum was checked above.
			usable := uint64(len(members)-2) * width
			plan.Groups = append(plan.Groups, Group{MemberIDs: members, OffsetBytes: previous, MemberBytes: width, UsableBytes: usable})
			plan.UsableBytes += usable
			plan.ParityBytes += 2 * width
		} else {
			for _, id := range members {
				plan.Reserved = append(plan.Reserved, ReservedExtent{DiskID: id, OffsetBytes: previous, Bytes: width})
				plan.ReservedBytes += width
			}
		}
		previous = end
	}
	return plan, nil
}
