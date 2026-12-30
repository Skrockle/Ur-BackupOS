package storageprov

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"filippo.io/age"
)

func layoutTargets(l Layout) []Target {
	targets := make([]Target, l.Disks())
	for i := range targets {
		targets[i] = Target{Slot: fmt.Sprintf("s%d", i), Serial: fmt.Sprintf("LAB%04d", i)}
	}
	return targets
}

func suggested(t *testing.T, disks int, tier Tier) Suggestion {
	t.Helper()
	for _, s := range Suggest(disks) {
		if s.Tier == tier {
			return s
		}
	}
	t.Fatalf("no %s for %d disks", tier, disks)
	return Suggestion{}
}

func TestSuggest(t *testing.T) {
	show := func(disks int) string {
		var out []string
		for _, s := range Suggest(disks) {
			text := fmt.Sprintf("%s %dx%d EC:%d", s.Tier, s.Layout.Groups, s.Layout.Width, s.Layout.Parity)
			if s.Reserve > 0 {
				text += fmt.Sprintf(" +%d", s.Reserve)
			}
			if s.Recommended {
				text += "*"
			}
			out = append(out, text)
		}
		return strings.Join(out, ", ")
	}
	for disks, want := range map[int]string{
		2:   "",
		3:   "balanced 1x3 EC:1*",
		4:   "space 1x4 EC:1, protection 1x4 EC:2*",
		8:   "space 1x8 EC:1, balanced 1x8 EC:2*, protection 1x8 EC:3",
		12:  "space 1x12 EC:2, balanced 1x12 EC:3*, protection 1x12 EC:4",
		17:  "space 1x16 EC:2 +1, balanced 1x16 EC:4 +1*, protection 1x16 EC:6 +1",
		18:  "balanced 2x9 EC:2*, protection 2x9 EC:3",
		24:  "space 2x12 EC:2, balanced 2x12 EC:3*, protection 2x12 EC:4",
		60:  "space 4x15 EC:2, balanced 4x15 EC:4*, protection 4x15 EC:6",
		120: "space 8x15 EC:2, balanced 8x15 EC:4*, protection 8x15 EC:6",
	} {
		if got := show(disks); got != want {
			t.Errorf("%d disks: %s, want %s", disks, got, want)
		}
	}
	for disks := 3; disks <= MaxPoolDisks; disks++ {
		all, recommended := Suggest(disks), 0
		for i, s := range all {
			if err := s.Layout.Check(); err != nil || s.Layout.Disks()+s.Reserve != disks || s.Reserve < 0 || s.Reserve > 7 {
				t.Fatalf("%d disks: %+v %v", disks, s, err)
			}
			if i > 0 && s.Layout.Parity <= all[i-1].Layout.Parity {
				t.Fatalf("%d disks: tiers do not differ: %+v", disks, all)
			}
			if s.Recommended {
				recommended++
			}
		}
		if recommended != 1 {
			t.Fatalf("%d disks: %d recommended", disks, recommended)
		}
	}
}

func TestLayoutCheck(t *testing.T) {
	for _, l := range []Layout{{}, {2, 1, 1}, {17, 2, 1}, {8, 0, 1}, {8, 5, 1}, {3, 2, 1}, {8, 2, 0}, {8, -1, 1}, {8, 2, 129}, {8, 2, 1 << 62}} {
		if l.Check() == nil {
			t.Error("accepted", l)
		}
	}
	for l, want := range map[Layout]int{{3, 1, 1}: 2, {4, 1, 1}: 3, {4, 2, 1}: 3, {8, 2, 1}: 6, {8, 4, 1}: 5, {16, 8, 1}: 9} {
		if err := l.Check(); err != nil || l.MinGroupDisks() != want {
			t.Error(l, err, l.MinGroupDisks())
		}
	}
	if got := (Layout{12, 3, 2}).Usable(10); got != 180 {
		t.Error("usable", got)
	}
}

// The whole life of a pool per size: plan, create, pool file, rescue bundle,
// reboot, engine arguments and rebuild.
func TestPoolOfEverySize(t *testing.T) {
	for _, disks := range []int{3, 4, 8, 12, 17, 24, 60, 120} {
		for _, s := range Suggest(disks) {
			t.Run(fmt.Sprintf("%d %s", disks, s.Tier), func(t *testing.T) {
				t.Parallel()
				poolLife(t, disks, s)
			})
		}
	}
}

func poolLife(t *testing.T, disks int, s Suggestion) {
	ctx, dir := context.Background(), t.TempDir()
	root, keys, file := filepath.Join(dir, "mnt"), filepath.Join(dir, "keys"), filepath.Join(dir, "pool", "pool.json")
	f := newPoolFakeOf(root, disks)
	for i := 1; i < len(f.disks); i++ {
		f.disks[i].FSType, f.disks[i].UUID, f.disks[i].Children = "", "", nil
	}
	shape := Shape{Layout: s.Layout}
	for i := s.Layout.Disks(); i < disks; i++ {
		shape.Reserve = append(shape.Reserve, fmt.Sprintf("LAB%04d", i))
	}
	targets := layoutTargets(s.Layout)
	plan, err := PlanPool(f.disks, targets, shape)
	if err != nil {
		t.Fatal(err)
	}
	if want := uint64(20<<30) * uint64((s.Layout.Width-s.Layout.Parity)*s.Layout.Groups); plan.Usable != want {
		t.Fatalf("usable %d, want %d", plan.Usable, want)
	}
	id, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	bundle := filepath.Join(dir, "bundle.age")
	res, err := Create(ctx, f, CreateRequest{Targets: targets, Shape: shape, Digest: plan.Digest, Service: "rustfs.service", MountRoot: root, KeyDir: keys, PoolFile: file, Recipient: id.Recipient().String(), BundleOut: bundle})
	if err != nil || res.Step != "done" || len(res.Slots) != s.Layout.Disks() {
		t.Fatal(res.Step, err)
	}
	for _, call := range f.calls {
		for _, d := range f.disks[1+s.Layout.Disks():] {
			if slices.Contains(strings.Fields(call), "/dev/"+d.Name) {
				t.Fatal("reserve disk touched:", call)
			}
		}
	}
	pool, err := ReadPool(file)
	if err != nil || pool.Layout != s.Layout || !slices.Equal(pool.Reserve, shape.Reserve) || len(pool.Slots) != s.Layout.Disks() {
		t.Fatalf("pool file %+v %v", pool, err)
	}
	for i, slot := range pool.Slots {
		if slot.Slot != targets[i].Slot || slot.Serial != targets[i].Serial {
			t.Fatalf("slot %d is %+v", i, slot)
		}
	}
	// The bundle alone brings the same pool file back.
	rescue := filepath.Join(dir, "rescue")
	if _, err := ExtractBundle(bundle, id.String(), rescue); err != nil {
		t.Fatal(err)
	}
	want, _ := os.ReadFile(file)
	if got, err := os.ReadFile(filepath.Join(rescue, "pool.json")); err != nil || !bytes.Equal(got, want) {
		t.Fatalf("pool file from the bundle: %v", err)
	}
	// The engine gets the slots in the order of the groups.
	paths := pool.Layout.EnginePaths(root)
	if len(paths) != s.Layout.Disks() || paths[0] != filepath.Join(root, "s0") || paths[len(paths)-1] != filepath.Join(root, fmt.Sprintf("s%d", len(paths)-1)) {
		t.Fatal("paths", paths)
	}
	if env := pool.Layout.EngineEnv(); !slices.Equal(env, []string{fmt.Sprintf("RUSTFS_STORAGE_CLASS_STANDARD=EC:%d", s.Layout.Parity), fmt.Sprintf("RUSTFS_ERASURE_SET_DRIVE_COUNT=%d", s.Layout.Width)}) {
		t.Fatal("environment", env)
	}
	// Rebuild keeps the shape and the reserve disks.
	members, err := PoolMembers(f.disks, root)
	if err != nil {
		t.Fatal(err)
	}
	f.calls = nil
	res, err = Reset(ctx, f, ResetRequest{Digest: PoolResetDigest(members, shape), Service: "rustfs.service", MountRoot: root, KeyDir: keys, PoolFile: file})
	if err != nil || res.Step != "done" {
		t.Fatal("reset", res.Step, err)
	}
	if after, err := ReadPool(file); err != nil || after.Layout != s.Layout || !slices.Equal(after.Reserve, shape.Reserve) {
		t.Fatalf("after reset %+v %v", after, err)
	}
	// Reboot: everything opens again, and no group stands without its disks.
	for i := range f.disks[1:] {
		f.disks[i+1].Children = nil
	}
	sys := &slotFake{pool: f, placed: map[string]bool{}}
	open, err := StartPool(ctx, f, sys, file, keys, root, PoolStart{})
	if err != nil || len(open.Opened) != s.Layout.Disks() {
		t.Fatalf("start %+v %v", open, err)
	}
	if missing, err := CheckSlots(sys, s.Layout, root); err != nil || len(missing) != 0 {
		t.Fatal(missing, err)
	}
}

// Failures count per group: spread over the groups a pool carries many, in one
// group only as many as this group can lose.
func TestFailuresCountPerGroup(t *testing.T) {
	inGroup := func(l Layout, group, n int) (gone []int) {
		for i := range n {
			gone = append(gone, group*l.Width+i)
		}
		return gone
	}
	spread := func(l Layout, n int) (gone []int) {
		for g := range l.Groups {
			gone = append(gone, inGroup(l, g, n)...)
		}
		return gone
	}
	for _, disks := range []int{3, 4, 8, 12, 17, 24, 60, 120} {
		for _, s := range Suggest(disks) {
			l := s.Layout
			most := l.Width - l.MinGroupDisks()
			last := l.Groups - 1
			for _, c := range []struct {
				name string
				gone []int
				want PoolState
			}{
				{"none", nil, PoolComplete},
				{"limit in every group", spread(l, most), PoolNoReserve},
				{"limit in the last group", inGroup(l, last, most), PoolNoReserve},
				{"one more in the last group", inGroup(l, last, most+1), PoolStopped},
			} {
				t.Run(fmt.Sprintf("%d %s %s", disks, s.Tier, c.name), func(t *testing.T) {
					t.Parallel()
					checkFailure(t, l, c.gone, c.want)
				})
			}
		}
	}
	// 24 disks, EC:3: three failures spread over two groups leave a reserve.
	checkFailure(t, Layout{12, 3, 2}, []int{0, 1, 12}, PoolReduced)
	// Six spread failures are fine, four in one group are not.
	checkFailure(t, Layout{12, 3, 2}, []int{0, 1, 2, 12, 13, 14}, PoolNoReserve)
	checkFailure(t, Layout{12, 3, 2}, []int{0, 1, 2, 3}, PoolStopped)
}

func checkFailure(t *testing.T, l Layout, gone []int, want PoolState) {
	t.Helper()
	dir := t.TempDir()
	root, keys, file := filepath.Join(dir, "mnt"), filepath.Join(dir, "keys"), filepath.Join(dir, "pool.json")
	f := newPoolFakeOf(root, l.Disks())
	pool := Pool{Shape: Shape{Layout: l}}
	if err := os.Mkdir(keys, 0o700); err != nil {
		t.Fatal(err)
	}
	for i, target := range layoutTargets(l) {
		pool.Slots = append(pool.Slots, PoolSlot{Slot: target.Slot, Serial: target.Serial, LUKSUUID: f.disks[i+1].UUID})
		if err := os.WriteFile(filepath.Join(keys, "ubos-"+target.Slot+".key"), []byte("00"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := writePool(file, pool); err != nil {
		t.Fatal(err)
	}
	unplug(f, gone...)
	h := CheckPoolHealth(f.disks, pool, root)
	if h.State != want || h.Mounted != l.Disks()-len(gone) || len(h.Missing) != len(gone) || len(h.Spares) != l.Groups || h.Layout != l {
		t.Fatalf("%+v without %v: %s, want %s", l, gone, h.State, want)
	}
	for i := range f.disks[1:] {
		f.disks[i+1].Children = nil
	}
	sys := &slotFake{pool: f, placed: map[string]bool{}}
	res, err := StartPool(context.Background(), f, sys, file, keys, root, PoolStart{Step: time.Millisecond})
	_, cerr := CheckSlots(sys, l, root)
	switch want {
	case PoolComplete:
		if err != nil || cerr != nil || len(sys.placed) != 0 {
			t.Fatal("complete pool", err, cerr)
		}
	case PoolStopped:
		if err == nil || res.Degraded || cerr == nil || len(sys.placed) != 0 {
			t.Fatalf("started with too few disks in a group: %v %v", err, cerr)
		}
	default:
		if err == nil || !res.Degraded || cerr != nil || len(sys.placed) != len(gone) {
			t.Fatalf("not started: %+v %v %v", res, err, cerr)
		}
	}
}

// A group below its limit blocks although the pool as a whole has disks enough.
func TestCheckSlotsNamesTheGroup(t *testing.T) {
	f := newPoolFakeOf("/mnt/p", 24)
	unplug(f, 12, 13, 14, 15)
	sys := &slotFake{pool: f, placed: map[string]bool{"/mnt/p/s12": true, "/mnt/p/s13": true, "/mnt/p/s14": true, "/mnt/p/s15": true}}
	_, err := CheckSlots(sys, Layout{12, 3, 2}, "/mnt/p")
	if err == nil || !strings.Contains(err.Error(), "group 2 (s12 to s23) has only 8 of 12 disks, at least 9") {
		t.Fatal(err)
	}
}

// The standard pool keeps its file byte for byte: an earlier version must
// still open it after a rollback.
func TestStandardPoolFileIsUnchanged(t *testing.T) {
	_, slots := healthPool()
	file := filepath.Join(t.TempDir(), "pool.json")
	if err := writePool(file, standardPool(slots)); err != nil {
		t.Fatal(err)
	}
	old, _ := json.MarshalIndent(struct {
		Format string     `json:"format"`
		Slots  []PoolSlot `json:"slots"`
	}{"urbackupos-pool-v1", slots}, "", "  ")
	if got, _ := os.ReadFile(file); string(got) != string(old)+"\n" {
		t.Fatalf("changed:\n%s", got)
	}
	devices, _ := healthPool()
	members, _ := PoolMembers(devices, healthRoot)
	if PoolResetDigest(members, Shape{}) != ResetDigest(members) {
		t.Fatal("approval of the standard pool changed")
	}
}

func TestPoolFileRefusesUnknownOrContradictoryLayouts(t *testing.T) {
	_, slots := healthPool()
	raw, _ := json.Marshal(slots)
	seven, _ := json.Marshal(slots[:7])
	for name, text := range map[string]string{
		"unknown format":        `{"format":"urbackupos-pool-v3","layout":{"width":8,"parity":2,"groups":1},"slots":` + string(raw) + `}`,
		"v1 with layout":        `{"format":"urbackupos-pool-v1","layout":{"width":8,"parity":2,"groups":1},"slots":` + string(raw) + `}`,
		"v1 with reserve":       `{"format":"urbackupos-pool-v1","reserve":["LAB9999"],"slots":` + string(raw) + `}`,
		"v1 with seven slots":   `{"format":"urbackupos-pool-v1","slots":` + string(seven) + `}`,
		"v2 without layout":     `{"format":"urbackupos-pool-v2","slots":` + string(raw) + `}`,
		"wrong width":           `{"format":"urbackupos-pool-v2","layout":{"width":7,"parity":2,"groups":1},"slots":` + string(raw) + `}`,
		"wrong groups":          `{"format":"urbackupos-pool-v2","layout":{"width":8,"parity":2,"groups":2},"slots":` + string(raw) + `}`,
		"no parity":             `{"format":"urbackupos-pool-v2","layout":{"width":8,"parity":0,"groups":1},"slots":` + string(raw) + `}`,
		"too much parity":       `{"format":"urbackupos-pool-v2","layout":{"width":8,"parity":5,"groups":1},"slots":` + string(raw) + `}`,
		"unknown layout field":  `{"format":"urbackupos-pool-v2","layout":{"width":8,"parity":2,"groups":1,"x":1},"slots":` + string(raw) + `}`,
		"reserve is a slot":     `{"format":"urbackupos-pool-v2","layout":{"width":8,"parity":2,"groups":1},"reserve":["SERIAL-3"],"slots":` + string(raw) + `}`,
		"reserve disk repeated": `{"format":"urbackupos-pool-v2","layout":{"width":8,"parity":2,"groups":1},"reserve":["LAB9999","LAB9999"],"slots":` + string(raw) + `}`,
	} {
		file := filepath.Join(t.TempDir(), "pool.json")
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadPool(file); err == nil {
			t.Error("accepted:", name)
		}
		f := newPoolFake("/mnt/p")
		if _, err := StartPool(context.Background(), f, &slotFake{pool: f, placed: map[string]bool{}}, file, "/k", "/mnt/p", PoolStart{}); err == nil || len(f.calls) != 0 {
			t.Error("start went on:", name, f.calls)
		}
		members, _ := PoolMembers(f.disks, "/mnt/p")
		if _, err := Reset(context.Background(), f, ResetRequest{Digest: ResetDigest(members), Service: "rustfs.service", MountRoot: "/mnt/p", KeyDir: "/k", PoolFile: file}); err == nil || slices.ContainsFunc(f.calls, func(c string) bool { return !strings.HasPrefix(c, "lsblk") }) {
			t.Error("reset went on:", name, f.calls)
		}
	}
}

func TestPlanPoolRefusals(t *testing.T) {
	l := Layout{4, 1, 2}
	blank := func() *poolFake {
		f := newPoolFakeOf("/mnt/p", 10)
		for i := 1; i < len(f.disks); i++ {
			f.disks[i].FSType, f.disks[i].UUID, f.disks[i].Children = "", "", nil
		}
		return f
	}
	shape := Shape{Layout: l, Reserve: []string{"LAB0008"}}
	good, err := PlanPool(blank().disks, layoutTargets(l), shape)
	if err != nil {
		t.Fatal(err)
	}
	// The approval covers layout and reserve disks, not only the slots.
	for name, other := range map[string]Shape{
		"parity": {Layout: Layout{4, 2, 2}, Reserve: shape.Reserve}, "width": {Layout: Layout{8, 2, 1}, Reserve: shape.Reserve},
		"reserve": {Layout: l, Reserve: []string{"LAB0009"}}, "no reserve": {Layout: l},
	} {
		p, err := PlanPool(blank().disks, layoutTargets(l), other)
		if err != nil || p.Digest == good.Digest {
			t.Error("same approval for another", name, err)
		}
		f := blank()
		req := CreateRequest{Targets: layoutTargets(l), Shape: other, Digest: good.Digest, Service: "rustfs.service", MountRoot: "/mnt/p", KeyDir: "/k", PoolFile: "/x/pool.json"}
		if _, err := Create(context.Background(), f, req); err == nil || slices.ContainsFunc(f.calls, func(c string) bool { return !strings.HasPrefix(c, "lsblk") }) {
			t.Error("create went on:", name, err)
		}
	}
	for name, change := range map[string]func(*poolFake, *Shape){
		"reserve smaller than the pool": func(f *poolFake, _ *Shape) { f.disks[9].Size-- },
		"reserve with old data":         func(f *poolFake, _ *Shape) { f.disks[9].PTType = "gpt" },
		"reserve with old LUKS": func(f *poolFake, _ *Shape) {
			f.disks[9].FSType, f.disks[9].UUID = "crypto_LUKS", "12345678-2222-3333-4444-555555555555"
		},
		"reserve is a slot":  func(_ *poolFake, s *Shape) { s.Reserve = []string{"LAB0003"} },
		"reserve is missing": func(_ *poolFake, s *Shape) { s.Reserve = []string{"LAB7777"} },
		"system disk":        func(_ *poolFake, s *Shape) { s.Reserve = []string{"SYSTEM01"} },
		"other disk count":   func(_ *poolFake, s *Shape) { s.Layout.Groups = 1 },
	} {
		f, s := blank(), shape
		change(f, &s)
		if _, err := PlanPool(f.disks, layoutTargets(l), s); err == nil {
			t.Error("accepted:", name)
		}
	}
	// crypttab and fstab cannot hold the layout.
	f := blank()
	if _, err := Create(context.Background(), f, CreateRequest{Targets: layoutTargets(l), Shape: shape, Digest: good.Digest, Service: "rustfs.service", MountRoot: "/mnt/p", KeyDir: "/k", Crypttab: "/c", Fstab: "/f"}); err == nil || len(f.calls) != 0 {
		t.Error("created without a pool file", err)
	}
}

// 17 headers of 16 MiB are more than earlier versions accepted in one bundle.
func TestBundleHoldsMoreThanSixteenDisks(t *testing.T) {
	if testing.Short() {
		t.Skip("moves 288 MiB")
	}
	id, _ := age.GenerateX25519Identity()
	keys, l := t.TempDir(), Layout{9, 2, 2}
	f := &fake{headerSize: 16 << 20}
	for i, target := range layoutTargets(l) {
		f.devices = append(f.devices, Device{Name: "vd" + target.Slot, Type: "disk", Size: 20 << 30, Serial: target.Serial, FSType: "crypto_LUKS", UUID: fmt.Sprintf("aaaaaaaa-1111-2222-3333-%012d", i)})
		if err := os.WriteFile(filepath.Join(keys, "ubos-"+target.Slot+".key"), []byte("k"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	out := filepath.Join(t.TempDir(), "big.age")
	if _, err := CreateBundle(context.Background(), f, layoutTargets(l), Shape{Layout: l}, keys, id.Recipient().String(), out); err != nil {
		t.Fatal(err)
	}
	m, _, err := OpenBundle(out, id.String())
	if err != nil || m.Format != 2 || m.Shape.Layout != l || len(m.Slots) != 18 || m.Slots[10].Slot != "s10" {
		t.Fatalf("%+v %v", m.Shape, err)
	}
}
