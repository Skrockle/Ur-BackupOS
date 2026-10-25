package storage

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"
)

const tib = uint64(1 << 40)

func TestPlannerBoundsInventoryBeforeExpandingLayers(t *testing.T) {
	disks := make([]Disk, 129)
	for i := range disks {
		disks[i] = Disk{ID: fmt.Sprintf("disk-%03d", i), PhysicalID: fmt.Sprintf("physical-%03d", i), UsableBytes: uint64(i + 1)}
	}
	if plan, err := BuildPlan(disks); !errors.Is(err, ErrInventoryLimit) || len(plan.Groups) != 0 {
		t.Fatalf("oversized inventory must fail before expansion: groups=%d err=%v", len(plan.Groups), err)
	}
	if plan, err := BuildPlan(disks[:128]); err != nil || len(plan.Groups) == 0 {
		t.Fatalf("documented boundary must remain usable: groups=%d err=%v", len(plan.Groups), err)
	}
}

func TestPlannerBoundsIdentityLength(t *testing.T) {
	for _, physical := range []bool{false, true} {
		disks := disksWithSizes(4, 4, 4, 4)
		if physical {
			disks[0].PhysicalID = strings.Repeat("p", 257)
		} else {
			disks[0].ID = strings.Repeat("d", 257)
		}
		if _, err := BuildPlan(disks); !errors.Is(err, ErrInvalidDisk) {
			t.Fatalf("unbounded identity accepted: %v", err)
		}
	}
}

func disksWithSizes(sizes ...uint64) []Disk {
	disks := make([]Disk, len(sizes))
	for i, size := range sizes {
		id := string(rune('a' + i))
		disks[i] = Disk{ID: id, PhysicalID: "physical-" + id, UsableBytes: size * tib}
	}
	return disks
}

func TestEightEqualDisks(t *testing.T) {
	plan, err := BuildPlan(disksWithSizes(4, 4, 4, 4, 4, 4, 4, 4))
	if err != nil {
		t.Fatal(err)
	}
	if plan.RawBytes != 32*tib || plan.UsableBytes != 24*tib || plan.ParityBytes != 8*tib || plan.ReservedBytes != 0 {
		t.Fatalf("wrong RAID6 capacity: %+v", plan)
	}
	want := []Group{{MemberIDs: []string{"a", "b", "c", "d", "e", "f", "g", "h"}, OffsetBytes: 0, MemberBytes: 4 * tib, UsableBytes: 24 * tib}}
	if !reflect.DeepEqual(plan.Groups, want) {
		t.Fatalf("groups = %+v, want %+v", plan.Groups, want)
	}
}

func TestMixedDisksCreateTwoProtectedLayers(t *testing.T) {
	plan, err := BuildPlan(disksWithSizes(4, 4, 8, 8, 8, 8))
	if err != nil {
		t.Fatal(err)
	}
	if plan.RawBytes != 40*tib || plan.UsableBytes != 24*tib || plan.ParityBytes != 16*tib || plan.ReservedBytes != 0 {
		t.Fatalf("wrong mixed capacity: %+v", plan)
	}
	want := []Group{
		{MemberIDs: []string{"a", "b", "c", "d", "e", "f"}, MemberBytes: 4 * tib, UsableBytes: 16 * tib},
		{MemberIDs: []string{"c", "d", "e", "f"}, OffsetBytes: 4 * tib, MemberBytes: 4 * tib, UsableBytes: 8 * tib},
	}
	if !reflect.DeepEqual(plan.Groups, want) {
		t.Fatalf("groups = %+v, want %+v", plan.Groups, want)
	}
}

func TestUnprotectedRemainderIsReserved(t *testing.T) {
	plan, err := BuildPlan(disksWithSizes(4, 4, 4, 8))
	if err != nil {
		t.Fatal(err)
	}
	if plan.UsableBytes != 8*tib || plan.ReservedBytes != 4*tib || plan.ParityBytes != 8*tib || plan.RawBytes != 20*tib {
		t.Fatalf("unprotected space must not count as usable: %+v", plan)
	}
	want := []ReservedExtent{{DiskID: "d", OffsetBytes: 4 * tib, Bytes: 4 * tib}}
	if !reflect.DeepEqual(plan.Reserved, want) {
		t.Fatalf("reserved = %+v, want %+v", plan.Reserved, want)
	}
}

func TestPlannerRejectsInvalidPhysicalInventory(t *testing.T) {
	for _, name := range []string{"duplicate ID", "physical alias", "empty ID", "empty physical ID", "zero bytes"} {
		t.Run(name, func(t *testing.T) {
			disks := disksWithSizes(4, 4, 4, 4)
			switch name {
			case "duplicate ID":
				disks[1].ID = disks[0].ID
			case "physical alias":
				disks[1].PhysicalID = disks[0].PhysicalID
			case "empty ID":
				disks[0].ID = ""
			case "empty physical ID":
				disks[0].PhysicalID = ""
			case "zero bytes":
				disks[0].UsableBytes = 0
			}
			plan, err := BuildPlan(disks)
			if !errors.Is(err, ErrInvalidDisk) {
				t.Fatalf("want invalid disk, got plan=%+v err=%v", plan, err)
			}
			if len(plan.Groups) != 0 || plan.UsableBytes != 0 {
				t.Fatalf("failed inventory yielded usable plan: %+v", plan)
			}
		})
	}
}

func TestPlannerRequiresFourDisks(t *testing.T) {
	for _, disks := range [][]Disk{nil, disksWithSizes(4, 4, 4)} {
		if _, err := BuildPlan(disks); !errors.Is(err, ErrInsufficientDisks) {
			t.Fatalf("want insufficient disks, got %v", err)
		}
	}
}

func TestPlannerRejectsCapacityOverflow(t *testing.T) {
	disks := disksWithSizes(1, 1, 1, 1)
	disks[0].UsableBytes = math.MaxUint64
	plan, err := BuildPlan(disks)
	if !errors.Is(err, ErrCapacityOverflow) || len(plan.Groups) != 0 {
		t.Fatalf("overflow must fail closed: %+v %v", plan, err)
	}
}

func TestPlannerAcceptsLargeNonOverflowingCapacity(t *testing.T) {
	quarter := uint64(math.MaxUint64 / 4)
	disks := disksWithSizes(1, 1, 1, 1)
	for i := range disks {
		disks[i].UsableBytes = quarter
	}
	plan, err := BuildPlan(disks)
	if err != nil {
		t.Fatal(err)
	}
	if plan.RawBytes != math.MaxUint64-3 || plan.UsableBytes != 2*quarter || plan.ParityBytes != 2*quarter {
		t.Fatalf("wrong large capacity: %+v", plan)
	}
}

func TestPlannerIsDeterministicAndDoesNotMutateInventory(t *testing.T) {
	disks := disksWithSizes(4, 4, 8, 8, 8, 8)
	want, err := BuildPlan(disks)
	if err != nil {
		t.Fatal(err)
	}
	reversed := append([]Disk(nil), disks...)
	for i, j := 0, len(reversed)-1; i < j; i, j = i+1, j-1 {
		reversed[i], reversed[j] = reversed[j], reversed[i]
	}
	before := append([]Disk(nil), reversed...)
	got, err := BuildPlan(reversed)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("input order changed plan: %+v != %+v", got, want)
	}
	if !reflect.DeepEqual(reversed, before) {
		t.Fatal("planner mutated input inventory")
	}
}

func TestEachLayerSurvivesAnyTwoPhysicalDiskFailures(t *testing.T) {
	disks := disksWithSizes(2, 4, 4, 8, 8, 8, 8)
	plan, err := BuildPlan(disks)
	if err != nil {
		t.Fatal(err)
	}
	physical := make(map[string]string)
	for _, disk := range disks {
		physical[disk.ID] = disk.PhysicalID
	}
	for _, group := range plan.Groups {
		seen := make(map[string]bool)
		for _, id := range group.MemberIDs {
			if physical[id] == "" || seen[physical[id]] {
				t.Fatalf("invalid failure domains: %+v", group)
			}
			seen[physical[id]] = true
		}
		if len(seen) < 4 {
			t.Fatalf("unprotected group: %+v", group)
		}
		for i := 0; i < len(disks); i++ {
			for j := i + 1; j < len(disks); j++ {
				lost := 0
				for _, id := range group.MemberIDs {
					if physical[id] == disks[i].PhysicalID || physical[id] == disks[j].PhysicalID {
						lost++
					}
				}
				if lost > 2 {
					t.Fatalf("two physical failures lost %d members in %+v", lost, group)
				}
			}
		}
	}
}
