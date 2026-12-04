package slotswitch

import (
	"context"
	"errors"
	"strings"
	"testing"
)

const dig = "sha256:0000000000000000000000000000000000000000000000000000000000000000"

type fake struct {
	open          bool
	running       Slot
	def           Slot
	tryNext       Slot
	failAt        string
	healthErr     error
	reconcileErrs int
	events        []string
}

func (f *fake) hit(n string) error {
	f.events = append(f.events, n)
	if f.failAt == n {
		return errors.New("injected " + n)
	}
	return nil
}
func (f *fake) Close(context.Context) error   { f.open = false; return f.hit("close") }
func (f *fake) Drained(context.Context) error { return f.hit("drain") }
func (f *fake) Open(context.Context) error {
	if err := f.hit("open"); err != nil {
		return err
	}
	f.open = true
	return nil
}
func (f *fake) Backup(context.Context) (string, error) { return "b1", f.hit("backup") }
func (f *fake) Verify(context.Context, string) error   { return f.hit("backupverify") }
func (f *fake) SyncInactive(context.Context, Slot, string) error {
	return f.hit("sync")
}
func (f *fake) Running(context.Context) (Slot, error) { return f.running, nil }
func (f *fake) TryOnce(_ context.Context, s Slot) error {
	if err := f.hit("tryonce"); err != nil {
		return err
	}
	f.tryNext = s
	return nil
}
func (f *fake) SetDefault(_ context.Context, s Slot) error {
	if err := f.hit("setdefault"); err != nil {
		return err
	}
	f.def = s
	return nil
}
func (f *fake) Check(context.Context) error { return f.healthErr }
func (f *fake) Reconcile(context.Context) error {
	if f.reconcileErrs > 0 {
		f.reconcileErrs--
		return errors.New("reconcile failed")
	}
	return f.hit("reconcile")
}

type slotsAdapter struct{ f *fake }

func (a slotsAdapter) SyncInactive(c context.Context, s Slot, v string) error {
	return a.f.SyncInactive(c, s, v)
}
func (a slotsAdapter) Verify(c context.Context, s Slot, d string) error {
	return a.f.hit("slotverify")
}

type backupAdapter struct{ f *fake }

func (a backupAdapter) Backup(c context.Context) (string, error) { return a.f.Backup(c) }
func (a backupAdapter) Verify(c context.Context, r string) error { return a.f.hit("backupverify") }

func newM(t *testing.T, f *fake) *Machine {
	t.Helper()
	m, err := New(t.TempDir(), Deps{Gate: f, Backup: backupAdapter{f}, Slots: slotsAdapter{f}, Boot: f, Health: f, Reconciler: f})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// reboot simulates the one-shot boot: the new slot runs unless startFails.
func (f *fake) reboot(startFails bool) {
	if f.tryNext != "" && !startFails {
		f.running = f.tryNext
	}
	f.tryNext = ""
}

func TestHappyPathConfirms(t *testing.T) {
	f := &fake{running: SlotA, def: SlotA, open: true}
	m := newM(t, f)
	ctx := context.Background()
	if err := m.Begin(ctx, "1.2.3", dig); err != nil {
		t.Fatal(err)
	}
	if f.open || f.def != SlotA {
		t.Fatal("intake must be closed and default unchanged before reboot")
	}
	f.reboot(false)
	j, err := m.Resume(ctx)
	if err != nil || j.Outcome != OutcomeConfirmed || j.Step != StepDone || f.def != SlotB || !f.open {
		t.Fatal(j, err, f.def, f.open)
	}
	// backup happens before sync
	ev := strings.Join(f.events, ",")
	if strings.Index(ev, "backupverify") > strings.Index(ev, "sync") {
		t.Fatal("backup after sync", ev)
	}
}

func TestStartFailureRollsBack(t *testing.T) {
	f := &fake{running: SlotA, def: SlotA, open: true}
	m := newM(t, f)
	ctx := context.Background()
	if err := m.Begin(ctx, "1.2.3", dig); err != nil {
		t.Fatal(err)
	}
	f.reboot(true)
	j, err := m.Resume(ctx)
	if err != nil || j.Outcome != OutcomeRolledBack || f.def != SlotA || !f.open {
		t.Fatal(j, err, f.def, f.open)
	}
}

func TestUnhealthyNewSlotRollsBack(t *testing.T) {
	f := &fake{running: SlotA, def: SlotA, open: true, healthErr: errors.New("sick")}
	m := newM(t, f)
	ctx := context.Background()
	if err := m.Begin(ctx, "1.2.3", dig); err != nil {
		t.Fatal(err)
	}
	f.reboot(false)
	j, err := m.Resume(ctx)
	if err != nil || j.Outcome != OutcomeRolledBack || f.def != SlotA {
		t.Fatal(j, err, f.def)
	}
}

func TestFailuresBeforeSwitchAbortAndReopen(t *testing.T) {
	for _, at := range []string{"drain", "backup", "backupverify", "sync", "slotverify", "tryonce"} {
		f := &fake{running: SlotA, def: SlotA, open: true, failAt: at}
		m := newM(t, f)
		if err := m.Begin(context.Background(), "1.2.3", dig); err == nil {
			t.Fatal(at, "expected error")
		}
		j, _ := m.Journal()
		if j.Step != StepDone || j.Outcome != OutcomeAborted || !f.open || f.tryNext != "" {
			t.Fatal(at, j, f.open)
		}
	}
}

func TestReconcileFailureKeepsIntakeClosedThenResumes(t *testing.T) {
	f := &fake{running: SlotA, def: SlotA, open: true, reconcileErrs: 2}
	m := newM(t, f)
	ctx := context.Background()
	if err := m.Begin(ctx, "1.2.3", dig); err != nil {
		t.Fatal(err)
	}
	f.reboot(false)
	if _, err := m.Resume(ctx); err == nil || f.open {
		t.Fatal("must stay closed", err, f.open)
	}
	if _, err := m.Resume(ctx); err == nil || f.open {
		t.Fatal("must stay closed again", err)
	}
	j, err := m.Resume(ctx)
	if err != nil || j.Step != StepDone || !f.open || j.Outcome != OutcomeConfirmed {
		t.Fatal(j, err)
	}
}

func TestCrashAfterSyncedResumesAsAbort(t *testing.T) {
	f := &fake{running: SlotA, def: SlotA, open: true}
	m := newM(t, f)
	// Simulate a crash after the "synced" journal: write it directly.
	j := Journal{Step: StepSynced, Version: "1.2.3", Digest: dig, Old: SlotA, New: SlotB}
	if err := m.save(j); err != nil {
		t.Fatal(err)
	}
	f.open = false
	got, err := m.Resume(context.Background())
	if err != nil || got.Outcome != OutcomeAborted || !f.open {
		t.Fatal(got, err)
	}
}

func TestUnexpectedRunningSlotBeforeSwitchStaysClosed(t *testing.T) {
	f := &fake{running: SlotB, def: SlotA}
	m := newM(t, f)
	if err := m.save(Journal{Step: StepPreparing, Version: "1", Digest: dig, Old: SlotA, New: SlotB}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Resume(context.Background()); err == nil || f.open {
		t.Fatal("must fail closed", err)
	}
}

func TestBusyAndInvalidInput(t *testing.T) {
	f := &fake{running: SlotA, open: true}
	m := newM(t, f)
	ctx := context.Background()
	if m.Begin(ctx, "bad version!", dig) == nil || m.Begin(ctx, "1", "sha256:zz") == nil {
		t.Fatal("invalid input accepted")
	}
	if err := m.Begin(ctx, "1.0", dig); err != nil {
		t.Fatal(err)
	}
	if err := m.Begin(ctx, "1.1", dig); !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}
}

func TestCorruptJournalFailsClosed(t *testing.T) {
	f := &fake{running: SlotA, open: true}
	m := newM(t, f)
	if err := m.save(Journal{Step: "weird"}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Resume(context.Background()); err == nil {
		t.Fatal("corrupt journal accepted")
	}
	if err := m.Begin(context.Background(), "1.0", dig); err == nil {
		t.Fatal("begin on corrupt journal")
	}
}
