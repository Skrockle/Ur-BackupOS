package storageprov

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// newBlankFake models a fresh appliance: system disk plus eight empty disks.
func newBlankFake(root string) *poolFake {
	f := newPoolFake(root)
	for i := 1; i < len(f.disks); i++ {
		f.disks[i].FSType, f.disks[i].UUID, f.disks[i].Children = "", "", nil
	}
	return f
}

func createRequest(t *testing.T, f *poolFake) CreateRequest {
	t.Helper()
	dir := t.TempDir()
	for _, p := range []string{"crypttab", "fstab"} {
		if err := os.WriteFile(filepath.Join(dir, p), []byte("# system\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	targets := make([]Target, 8)
	for i := range targets {
		targets[i] = Target{Slot: fmt.Sprintf("s%d", i), Serial: fmt.Sprintf("LAB%04d", i)}
	}
	plan, err := BuildPlan(f.disks, targets)
	if err != nil {
		t.Fatal(err)
	}
	return CreateRequest{Targets: targets, Digest: plan.Digest, Service: "rustfs.service", MountRoot: f.dirRoot, KeyDir: filepath.Join(dir, "keys"), Crypttab: filepath.Join(dir, "crypttab"), Fstab: filepath.Join(dir, "fstab")}
}

func TestCreateBuildsAPoolOnEightBlankDisks(t *testing.T) {
	f := newBlankFake("/mnt/pool")
	req := createRequest(t, f)
	res, err := Create(context.Background(), f, req)
	if err != nil || res.Step != "done" || !res.BundleRequired || len(res.Slots) != 8 {
		t.Fatal(res, err)
	}
	format, start := -1, -1
	for i, c := range f.calls {
		switch {
		case strings.Contains(c, "luksFormat") && format < 0:
			format = i
		case strings.HasPrefix(c, "systemctl start rustfs.service"):
			start = i
		case strings.HasPrefix(c, "systemctl stop"), strings.HasPrefix(c, "umount"), strings.HasPrefix(c, "cryptsetup close"):
			t.Fatal("create must not release or stop anything:", c)
		}
		if strings.Contains(c, "vda") && (strings.Contains(c, "luksFormat") || strings.Contains(c, "mkfs")) {
			t.Fatal("touched the system disk")
		}
	}
	if !(format >= 0 && format < start) {
		t.Fatal("wrong order", format, start)
	}
	if m, err := PoolMembers(f.disks, f.dirRoot); err != nil || len(m) != 8 {
		t.Fatal("pool not created", m, err)
	}
	crypttab, _ := os.ReadFile(req.Crypttab)
	if strings.Count(string(crypttab), "\nubos-s") != 8 {
		t.Fatal("boot files not persisted:", string(crypttab))
	}
}

func TestCreateRefusesBeforeAnyCommand(t *testing.T) {
	cases := map[string]func(f *poolFake, r *CreateRequest){
		"stale digest":  func(f *poolFake, r *CreateRequest) { r.Digest = strings.Repeat("a", 64) },
		"bad service":   func(f *poolFake, r *CreateRequest) { r.Service = "x; reboot" },
		"seven disks":   func(f *poolFake, r *CreateRequest) { r.Targets = r.Targets[:7] },
		"slot order":    func(f *poolFake, r *CreateRequest) { r.Targets[0].Slot, r.Targets[1].Slot = "s1", "s0" },
		"half bundle":   func(f *poolFake, r *CreateRequest) { r.Recipient = "age1" + strings.Repeat("q", 58) },
		"disk changed":  func(f *poolFake, r *CreateRequest) { f.disks[4].PTType = "gpt" },
		"system serial": func(f *poolFake, r *CreateRequest) { r.Targets[2].Serial = "SYSTEM01" },
		"old luks": func(f *poolFake, r *CreateRequest) {
			f.disks[3].FSType, f.disks[3].UUID = "crypto_LUKS", "12345678-2222-3333-4444-555555555555"
			plan, _ := BuildPlan(f.disks, r.Targets)
			r.Digest = plan.Digest // even an approved plan never overwrites old LUKS data
		},
	}
	for name, change := range cases {
		f := newBlankFake("/mnt/pool")
		req := createRequest(t, f)
		change(f, &req)
		if _, err := Create(context.Background(), f, req); err == nil {
			t.Fatal(name, "accepted")
		}
		for _, c := range f.calls {
			if !strings.HasPrefix(c, "lsblk") {
				t.Fatal(name, "ran a command before all checks passed:", c)
			}
		}
	}
}

func TestCreateRefusesWhenAPoolExists(t *testing.T) {
	f := newPoolFake("/mnt/pool")
	targets := make([]Target, 8)
	for i := range targets {
		targets[i] = Target{Slot: fmt.Sprintf("s%d", i), Serial: fmt.Sprintf("LAB%04d", i)}
	}
	_, err := Create(context.Background(), f, CreateRequest{Targets: targets, Digest: strings.Repeat("a", 64), Service: "rustfs.service", MountRoot: "/mnt/pool", KeyDir: "/k", Crypttab: "/c", Fstab: "/f"})
	if err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatal(err)
	}
}

func TestCreateStopsAtFirstFailureWithoutStartingTheService(t *testing.T) {
	for _, failOn := range []string{"luksFormat", "mkfs.xfs", "mount"} {
		f := newBlankFake("/mnt/pool")
		req := createRequest(t, f)
		f.failOn = failOn
		res, err := Create(context.Background(), f, req)
		if err == nil || res.Step == "done" {
			t.Fatal("failure hidden", failOn)
		}
		for _, c := range f.calls {
			if strings.HasPrefix(c, "systemctl start") {
				t.Fatal("service started after failure", failOn)
			}
		}
	}
}

func TestProgressNamesEveryStepInOrderAndTheOneThatFailed(t *testing.T) {
	record := func(steps *[]string) Progress {
		return func(step string, done, total int) {
			if step == StepDisks {
				step = fmt.Sprintf("%s %d/%d", step, done, total)
			}
			*steps = append(*steps, step)
		}
	}
	disks := make([]string, 0, PoolSlots+1)
	for i := range PoolSlots + 1 {
		disks = append(disks, fmt.Sprintf("disks %d/%d", i, PoolSlots))
	}
	var got []string
	f := newBlankFake("/mnt/pool")
	req := createRequest(t, f)
	req.Progress = record(&got)
	if _, err := Create(context.Background(), f, req); err != nil {
		t.Fatal(err)
	}
	if want := "check," + strings.Join(disks, ",") + ",boot,service"; strings.Join(got, ",") != want {
		t.Fatal(got)
	}
	got = nil
	f = newPoolFake("/mnt/pool")
	reset := resetRequest(t, f)
	reset.Progress = record(&got)
	if _, err := Reset(context.Background(), f, reset); err != nil {
		t.Fatal(err)
	}
	if want := "check,stop,release," + strings.Join(disks, ",") + ",boot,service"; strings.Join(got, ",") != want {
		t.Fatal(got)
	}
	got = nil
	f = newBlankFake("/mnt/pool")
	req = createRequest(t, f)
	req.Digest, req.Progress = strings.Repeat("a", 64), record(&got)
	if _, err := Create(context.Background(), f, req); err == nil || strings.Join(got, ",") != "check" {
		t.Fatal(err, got)
	}
}

// The pool is not called ready before its storage answers.
func TestPoolWaitsForTheAnswerOfTheStorage(t *testing.T) {
	silent := errors.New("no answer")
	for _, answer := range []error{nil, silent} {
		var got []string
		tell := func(step string, _, _ int) { got = append(got, step) }
		ready := func(context.Context) error {
			if got[len(got)-1] != StepReady {
				t.Fatal("asked during another step", got)
			}
			return answer
		}
		f := newBlankFake("/mnt/pool")
		req := createRequest(t, f)
		req.Progress, req.Ready = tell, ready
		if _, err := Create(context.Background(), f, req); err != answer || got[len(got)-1] != StepReady {
			t.Fatal(err, got)
		}
		got = nil
		f = newPoolFake("/mnt/pool")
		reset := resetRequest(t, f)
		reset.Progress, reset.Ready = tell, ready
		if _, err := Reset(context.Background(), f, reset); err != answer || got[len(got)-1] != StepReady {
			t.Fatal(err, got)
		}
	}
}
