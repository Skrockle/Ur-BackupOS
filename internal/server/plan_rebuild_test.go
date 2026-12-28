package server

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/load"
	"ur-backupos/internal/privatefs"
	native "ur-backupos/internal/restic"
	"ur-backupos/internal/state"
)

func (f *planFixture) rebuild(plan string) (RebuiltPlan, error) {
	return rebuildPlanRestore(context.Background(), f.cfg, plan, modelInitialize, noTools)
}

// newDisk removes what a configuration backup does not contain.
func newDisk(t *testing.T, f *planFixture, plan string) planPaths {
	t.Helper()
	p := f.cfg.AgentPlans.plan(plan)
	// Moved away, not deleted: a new directory could otherwise get the inode
	// of the old one and would then count as the old disk.
	old := t.TempDir()
	for i, dir := range []string{p.destinations(), p.target(), p.runtime(), p.scratch(), f.cfg.AgentPlans.RuntimeDirectory} {
		if err := os.Rename(dir, filepath.Join(old, strconv.Itoa(i))); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
	}
	return p
}

// contents lists every file with its bytes.
func contents(t *testing.T, dirs ...string) map[string]string {
	t.Helper()
	all := map[string]string{}
	for _, dir := range dirs {
		if err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				all[p] = "directory"
				return nil
			}
			data, err := os.ReadFile(p)
			all[p] = string(data)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	return all
}

func (f *planFixture) reopen(t *testing.T) *planServices {
	t.Helper()
	store, err := state.Open(context.Background(), f.cfg.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	f.store = store
	t.Cleanup(func() { store.Close() })
	return f.open(t)
}

func TestRebuiltPlanOpensAgain(t *testing.T) {
	f := newPlanFixture(t, "a")
	f.create(t, "a")
	if _, err := f.rebuild("a"); err == nil {
		t.Fatal("rebuilt while the state is in use")
	}
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	p := newDisk(t, f, "a")
	before := contents(t, p.bundle(), p.registry())
	result, err := f.rebuild("a")
	if err != nil || result.PolicyID != "a" || len(result.Open)+len(result.Waiting) != 0 {
		t.Fatal(result, err)
	}
	if !reflect.DeepEqual(before, contents(t, p.bundle(), p.registry())) {
		t.Fatal("plan or registration changed")
	}
	s := f.reopen(t)
	if ids := planIDs(s); len(ids) != 1 || len(s.blocked) != 0 || s.jobs.restoreDestinations[0].ID() != "restore-a" {
		t.Fatal(ids, s.blocked)
	}
}

// A rebuilt plan must survive the next change of the disk order as well: its
// new restore folder is recognized by the file system, not the device number.
func TestRebuiltPlanKnowsItsNewRestoreFolder(t *testing.T) {
	f := newPlanFixture(t, "a", "b")
	f.create(t, "a")
	f.create(t, "b")
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	p := newDisk(t, f, "a")
	newDisk(t, f, "b")
	for _, plan := range []string{"a", "b"} {
		if _, err := f.rebuild(plan); err != nil {
			t.Fatal(plan, err)
		}
	}
	root, err := os.Open(p.target())
	if err != nil {
		t.Fatal(err)
	}
	pin, err := privatefs.PinDirectory(root)
	root.Close()
	if err != nil {
		t.Fatal(err)
	}
	if pin.Stable != "" {
		found := false
		for _, data := range contents(t, p.destinations()) {
			found = found || strings.Contains(data, `"stable_identity":"`+pin.Stable+`"`)
		}
		if !found {
			t.Fatal("rebuilt restore folder known by its device number only")
		}
	}
	if err := errors.Join(os.Rename(p.target(), p.target()+"-old"), os.Mkdir(p.target(), 0o700)); err != nil {
		t.Fatal(err)
	}
	s := f.reopen(t)
	if !reflect.DeepEqual(planIDs(s), []string{"b"}) || !reflect.DeepEqual(s.blocked, []BlockedPlan{{"a", PlanDirectory}}) {
		t.Fatal("other restore folder accepted after a rebuild", planIDs(s), s.blocked)
	}
}

func TestRebuildRefusesExistingDirectories(t *testing.T) {
	f := newPlanFixture(t, "a")
	f.create(t, "a")
	f.store.Close()
	p := f.cfg.AgentPlans.plan("a")
	all := []string{p.destinations(), p.target(), p.runtime(), p.scratch()}
	for _, keep := range all {
		for _, dir := range all {
			if err := os.RemoveAll(dir); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Mkdir(keep, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(keep, "foreign"), []byte("kept"), 0o600); err != nil {
			t.Fatal(err)
		}
		before := contents(t, p.base)
		if _, err := f.rebuild("a"); err == nil {
			t.Fatal("rebuilt beside", keep)
		}
		if !reflect.DeepEqual(before, contents(t, p.base)) {
			t.Fatal("refusal changed the plan directory", keep)
		}
	}
}

func TestRebuildRefusesWhatDoesNotMatch(t *testing.T) {
	for name, damage := range map[string]func(t *testing.T, f *planFixture, p planPaths) string{
		"unknown plan": func(*testing.T, *planFixture, planPaths) string { return "c" },
		"foreign registration": func(t *testing.T, f *planFixture, p planPaths) string {
			if err := errors.Join(os.RemoveAll(p.registry()), os.CopyFS(p.registry(), os.DirFS(f.cfg.AgentPlans.plan("b").registry()))); err != nil {
				t.Fatal(err)
			}
			return "a"
		},
		"missing registration": func(t *testing.T, _ *planFixture, p planPaths) string {
			if err := os.RemoveAll(p.registry()); err != nil {
				t.Fatal(err)
			}
			return "a"
		},
		"changed bundle": func(t *testing.T, _ *planFixture, p planPaths) string {
			if err := os.WriteFile(filepath.Join(p.bundle(), planBundleFile), []byte("{}"), 0o600); err != nil {
				t.Fatal(err)
			}
			return "a"
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newPlanFixture(t, "a", "b")
			f.create(t, "a")
			f.create(t, "b")
			f.store.Close()
			p := newDisk(t, f, "a")
			plan := damage(t, f, p)
			before := contents(t, f.cfg.AgentPlans.Directory)
			if _, err := f.rebuild(plan); err == nil {
				t.Fatal("accepted")
			}
			if !reflect.DeepEqual(before, contents(t, f.cfg.AgentPlans.Directory)) {
				t.Fatal("refusal changed the plans")
			}
		})
	}
}

func TestRebuildNeedsTheLauncherOfThisRelease(t *testing.T) {
	f := newPlanFixture(t, "a")
	f.create(t, "a")
	f.store.Close()
	p := newDisk(t, f, "a")
	before := contents(t, p.base)
	_, err := rebuildPlanRestore(context.Background(), f.cfg, "a", modelInitialize, func(AgentPlans, planRecord) error { return errors.New("other digest") })
	if !errors.Is(err, ErrPlanLauncher) || !reflect.DeepEqual(before, contents(t, p.base)) {
		t.Fatal(err)
	}
	if _, err := f.rebuild("a"); err != nil {
		t.Fatal("not repeatable with the right program", err)
	}
}

func TestInterruptedRebuildStaysClosedAndRepeats(t *testing.T) {
	f := newPlanFixture(t, "a")
	f.create(t, "a")
	f.store.Close()
	p := newDisk(t, f, "a")
	stop := func(ctx context.Context, c native.Config) error {
		return errors.Join(modelInitialize(ctx, c), errors.New("power lost"))
	}
	if _, err := rebuildPlanRestore(context.Background(), f.cfg, "a", stop, noTools); err == nil {
		t.Fatal("interrupted run reported as done")
	}
	// Everything exists, but the end was never recorded.
	s := f.reopen(t)
	if len(s.records) != 0 || len(s.blocked) != 1 {
		t.Fatal("half rebuilt plan opened", s.records, s.blocked)
	}
	if err := errors.Join(f.store.Close()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p.target(), "left"), []byte("kept"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.rebuild("a"); err != nil {
		t.Fatal(err)
	}
	if kept, _ := filepath.Glob(p.at("restore-interrupted-*/restore-target/left")); len(kept) != 1 {
		t.Fatal("content of the interrupted run not kept")
	}
	if s := f.reopen(t); len(s.records) != 1 || len(s.blocked) != 0 {
		t.Fatal(s.blocked)
	}
	f.store.Close()
	if _, err := f.rebuild("a"); err == nil {
		t.Fatal("finished rebuild repeated")
	}
}

func TestRebuiltPlanEndsTheInterruptedRestore(t *testing.T) {
	f := newPlanFixture(t, "a")
	f.create(t, "a")
	job, execution, _ := hungRestore(t, f, "a")
	newDisk(t, f, "a")
	ctx := context.Background()
	result, err := f.rebuild("a")
	if err != nil || !reflect.DeepEqual(result.Open, []RestoreLeft{{job, execution}}) {
		t.Fatal(result, err)
	}
	ended, err := AbandonRestore(ctx, f.cfg, job, execution, "new system disk")
	if err != nil || ended.Server != "ready-to-start" || ended.Files.Journal || ended.Files.Box {
		t.Fatal(ended, err)
	}
	f.reopen(t)
	inventory, err := f.store.Inventory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range inventory {
		if c.ID == job && (c.State == "succeeded" || c.State == "running" || c.State == "reconciling") {
			t.Fatal("interrupted restore ended as", c.State)
		}
	}
	// The plan is free again.
	if err := f.store.Enqueue(ctx, state.Job{ID: "next", PolicyID: "a"}); err != nil {
		t.Fatal(err)
	}
	if c, err := f.store.ClaimNextObservedScoped(ctx, time.Now().UTC(), 1, time.Minute, load.Sample{}, state.ClaimScope{PolicyIDs: []string{"a"}, Kinds: []string{"backup"}}); err != nil || c.ID != "next" {
		t.Fatal(c.ID, err)
	}
}

func TestRestoreForTheOldDiskIsNamedAndNeverStarts(t *testing.T) {
	f := newPlanFixture(t, "a")
	f.create(t, "a")
	ctx := context.Background()
	services := openAgentPlans(f.cfg, f.store, nil, f.opener())
	if err := f.store.Enqueue(ctx, state.Job{ID: "point", PolicyID: "a"}); err != nil {
		t.Fatal(err)
	}
	point, err := f.store.ClaimNextObservedScoped(ctx, time.Now().UTC(), 1, time.Minute, load.Sample{}, state.ClaimScope{PolicyIDs: []string{"a"}, Kinds: []string{"backup"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.store.Resolve(ctx, point, time.Now().UTC(), state.Outcome{JobID: point.ID, ExecutionID: point.ExecutionID, Status: state.Committed, Reference: strings.Repeat("a", 64), Quiescent: true}); err != nil {
		t.Fatal(err)
	}
	if err := f.store.CreateRestoreSelection(ctx, state.LocalVaultCaller(), "old", "point", []string{"."}, services.jobs.restoreDestinations[0]); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(services.dispatch.Close(), services.completion.Close(), services.jobs.Close()); err != nil {
		t.Fatal(err)
	}
	closeAgentRepositories(services.objects, services.gateway)
	f.store.Close()
	newDisk(t, f, "a")
	result, err := f.rebuild("a")
	if err != nil || !reflect.DeepEqual(result.Waiting, []string{"old"}) {
		t.Fatal(result, err)
	}
	s := f.reopen(t)
	d := s.jobs.restoreDestinations[0]
	scope := state.ClaimScope{PolicyIDs: []string{"a"}, RestoreOnly: []string{"a"}, Kinds: []string{"restore"}, Restores: []state.RestoreClaimCapability{{PolicyID: "a", DestinationID: d.ID(), DestinationDigest: d.Fingerprint(), Selection: state.RestoreLiteralV2}}}
	if c, err := f.store.ClaimNextObservedScoped(ctx, time.Now().UTC(), 1, time.Minute, load.Sample{}, scope); err == nil {
		t.Fatal("restore for the old target started", c.ID)
	}
	if err := f.store.CreateRestoreSelection(ctx, state.LocalVaultCaller(), "new", "point", []string{"."}, d); err != nil {
		t.Fatal(err)
	}
	if c, err := f.store.ClaimNextObservedScoped(ctx, time.Now().UTC(), 1, time.Minute, load.Sample{}, scope); err != nil || c.ID != "new" {
		t.Fatal("new restore blocked by the old one", c.ID, err)
	}
}
