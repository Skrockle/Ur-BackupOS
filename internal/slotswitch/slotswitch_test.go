package slotswitch

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

const dig = "sha256:0000000000000000000000000000000000000000000000000000000000000000"

type fake struct {
	mu            sync.Mutex
	open          bool
	running, def  Slot
	pending       Slot
	boot          int
	failAt        string
	healthFails   int
	healthCalls   int
	reconcileErrs int
	syncs         []Slot
	events        []string
	clearFails    bool
	restoreErrs   int
	restores      int
	onArm         bool
	onCheck       func()
}

func (f *fake) hit(n string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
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
func (f *fake) SyncInactive(_ context.Context, s Slot, _ string) error {
	f.mu.Lock()
	f.syncs = append(f.syncs, s)
	f.mu.Unlock()
	return f.hit("sync")
}
func (f *fake) Running(context.Context) (Slot, error) { return f.running, nil }
func (f *fake) Default(context.Context) (Slot, error) { return f.def, nil }
func (f *fake) BootID(context.Context) (string, error) {
	return string(rune('a' + f.boot)), nil
}
func (f *fake) Pending(context.Context) (Slot, error) { return f.pending, nil }
func (f *fake) TryOnce(_ context.Context, s Slot) error {
	if f.onArm {
		f.pending = s // armed although it reports an error
	}
	if err := f.hit("tryonce"); err != nil {
		return err
	}
	f.pending = s
	return nil
}
func (f *fake) ClearTry(context.Context) error {
	if f.clearFails {
		return errors.New("clear failed")
	}
	f.pending = ""
	return nil
}
func (f *fake) SetDefault(_ context.Context, s Slot) error {
	if err := f.hit("setdefault"); err != nil {
		return err
	}
	f.def = s
	return nil
}
func (f *fake) Check(context.Context) error {
	f.healthCalls++
	if f.onCheck != nil {
		f.onCheck()
	}
	if f.healthFails > 0 {
		f.healthFails--
		return errors.New("sick")
	}
	return nil
}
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
func (a slotsAdapter) Verify(context.Context, Slot, string) error { return a.f.hit("slotverify") }

type backupAdapter struct{ f *fake }

func (a backupAdapter) Backup(c context.Context) (string, error) { return a.f.Backup(c) }
func (a backupAdapter) Verify(context.Context, string) error     { return a.f.hit("backupverify") }
func (a backupAdapter) Restore(_ context.Context, ref string) error {
	a.f.mu.Lock()
	defer a.f.mu.Unlock()
	if ref != "b1" {
		return errors.New("wrong backup reference")
	}
	if a.f.restoreErrs > 0 {
		a.f.restoreErrs--
		return errors.New("restore failed")
	}
	a.f.restores++
	a.f.events = append(a.f.events, "restore")
	return nil
}

func newF() *fake { return &fake{running: SlotA, def: SlotA, open: true} }

func newM(t *testing.T, f *fake) *Machine {
	t.Helper()
	return newMIn(t, t.TempDir(), f)
}

func newMIn(t *testing.T, dir string, f *fake) *Machine {
	t.Helper()
	m, err := New(dir, Deps{Gate: f, Backup: backupAdapter{f}, Slots: slotsAdapter{f}, Boot: f, Health: f, Reconciler: f, HealthWait: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// reboot: the one-shot slot boots once unless the start fails; otherwise default.
func (f *fake) reboot(startFails bool) {
	f.boot++
	target := f.def
	if f.pending != "" && !startFails {
		target = f.pending
	}
	f.pending = ""
	f.running = target
}

func TestHappyPathConfirms(t *testing.T) {
	f := newF()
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
	ev := strings.Join(f.events, ",")
	if strings.Index(ev, "backupverify") > strings.Index(ev, "sync") {
		t.Fatal("backup after sync", ev)
	}
}

func TestResumeBeforeRebootDecidesNothing(t *testing.T) {
	f := newF()
	m := newM(t, f)
	ctx := context.Background()
	if err := m.Begin(ctx, "1.2.3", dig); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ { // service restarts before the reboot
		j, err := m.Resume(ctx)
		if err != nil || j.Step != StepTrying || f.open || f.pending != SlotB {
			t.Fatal(j, err, f.open, f.pending)
		}
	}
	f.reboot(false)
	if j, err := m.Resume(ctx); err != nil || j.Outcome != OutcomeConfirmed {
		t.Fatal(j, err)
	}
}

func TestStartFailureRollsBack(t *testing.T) {
	f := newF()
	m := newM(t, f)
	ctx := context.Background()
	if err := m.Begin(ctx, "1.2.3", dig); err != nil {
		t.Fatal(err)
	}
	f.reboot(true)
	j, err := m.Resume(ctx)
	if err != nil || j.Outcome != OutcomeRolledBack || f.def != SlotA || !f.open || f.pending != "" || f.restores != 1 {
		t.Fatal(j, err, f.def, f.open, f.restores)
	}
}

func TestUnhealthyRollbackWaitsForRebootBeforeOpening(t *testing.T) {
	f := newF()
	f.healthFails = 99
	m := newM(t, f)
	ctx := context.Background()
	if err := m.Begin(ctx, "1.2.3", dig); err != nil {
		t.Fatal(err)
	}
	f.reboot(false)
	j, err := m.Resume(ctx)
	if err != nil || j.Step != StepRollback || f.open || f.def != SlotA || f.healthCalls != 3 {
		t.Fatal(j, err, f.open, f.def, f.healthCalls)
	}
	// Still on the sick slot: stay closed, and a new Begin must be refused
	// (it would overwrite the only good slot).
	if j, err = m.Resume(ctx); err != nil || j.Step != StepRollback || f.open {
		t.Fatal(j, err)
	}
	f.syncs = nil
	if err = m.Begin(ctx, "1.2.4", dig); !errors.Is(err, ErrBusy) || len(f.syncs) != 0 {
		t.Fatal(err, f.syncs)
	}
	f.reboot(false) // back on slot A
	j, err = m.Resume(ctx)
	if err != nil || j.Step != StepDone || j.Outcome != OutcomeRolledBack || !f.open || f.restores != 1 {
		t.Fatal(j, err, f.restores)
	}
	ev := strings.Join(f.events, ",")
	if strings.Index(ev, "restore") < 0 || strings.Index(ev, "restore") > strings.LastIndex(ev, "reconcile") {
		t.Fatal("restore must precede reconcile", ev)
	}

}

func TestConfirmedUpdateDoesNotRestore(t *testing.T) {
	f := newF()
	m := newM(t, f)
	ctx := context.Background()
	if err := m.Begin(ctx, "1.2.3", dig); err != nil {
		t.Fatal(err)
	}
	f.reboot(false)
	if _, err := m.Resume(ctx); err != nil || f.restores != 0 {
		t.Fatal(err, f.restores)
	}
}

func TestRestoreFailureKeepsIntakeClosedAndRetries(t *testing.T) {
	f := newF()
	f.healthFails = 99
	f.restoreErrs = 2
	m := newM(t, f)
	ctx := context.Background()
	if err := m.Begin(ctx, "1.2.3", dig); err != nil {
		t.Fatal(err)
	}
	f.reboot(false)
	if _, err := m.Resume(ctx); err != nil { // enters rollback wait
		t.Fatal(err)
	}
	f.reboot(false) // old slot runs again
	for i := 0; i < 2; i++ {
		j, err := m.Resume(ctx)
		if err == nil || f.open || j.Step != StepRestore {
			t.Fatal("must stay closed in restore", j, err, f.open)
		}
	}
	j, err := m.Resume(ctx)
	if err != nil || j.Step != StepDone || !f.open || f.restores != 1 {
		t.Fatal(j, err, f.restores)
	}
}

func TestBeginRefusesWhenRunningIsNotDefault(t *testing.T) {
	f := newF()
	f.running = SlotB // sick slot running, default still A
	m := newM(t, f)
	if err := m.Begin(context.Background(), "1.0", dig); err == nil || len(f.syncs) != 0 {
		t.Fatal("must refuse", err, f.syncs)
	}
	f = newF()
	f.pending = SlotB
	if err := newM(t, f).Begin(context.Background(), "1.0", dig); err == nil || len(f.syncs) != 0 {
		t.Fatal("armed one-shot accepted")
	}
}

func TestHealthRetrySucceeds(t *testing.T) {
	f := newF()
	f.healthFails = 2
	m := newM(t, f)
	ctx := context.Background()
	if err := m.Begin(ctx, "1.2.3", dig); err != nil {
		t.Fatal(err)
	}
	f.reboot(false)
	if j, err := m.Resume(ctx); err != nil || j.Outcome != OutcomeConfirmed {
		t.Fatal(j, err)
	}
}

func TestFailuresBeforeSwitchAbortAndReopen(t *testing.T) {
	for _, at := range []string{"drain", "backup", "backupverify", "sync", "slotverify", "tryonce"} {
		f := newF()
		f.failAt = at
		m := newM(t, f)
		if err := m.Begin(context.Background(), "1.2.3", dig); err == nil {
			t.Fatal(at, "expected error")
		}
		j, _ := m.Journal()
		if j.Step != StepDone || j.Outcome != OutcomeAborted || !f.open || f.pending != "" {
			t.Fatal(at, j, f.open)
		}
	}
}

func TestReconcileFailureKeepsIntakeClosedThenResumes(t *testing.T) {
	f := newF()
	f.reconcileErrs = 2
	m := newM(t, f)
	ctx := context.Background()
	if err := m.Begin(ctx, "1.2.3", dig); err != nil {
		t.Fatal(err)
	}
	f.reboot(false)
	for i := 0; i < 2; i++ {
		if _, err := m.Resume(ctx); err == nil || f.open {
			t.Fatal("must stay closed", err, f.open)
		}
	}
	j, err := m.Resume(ctx)
	if err != nil || j.Step != StepDone || !f.open || j.Outcome != OutcomeConfirmed {
		t.Fatal(j, err)
	}
}

func TestCrashAfterTryingJournalBeforeTryOnce(t *testing.T) {
	// Journal says trying, but the one-shot boot was never armed.
	f := newF()
	m := newM(t, f)
	if err := m.save(Journal{Step: StepTrying, BootID: "a", Version: "1.2.3", Digest: dig, Old: SlotA, New: SlotB}); err != nil {
		t.Fatal(err)
	}
	f.open = false
	j, err := m.Resume(context.Background())
	if err != nil || j.Outcome != OutcomeAborted || !f.open || f.pending != "" {
		t.Fatal(j, err)
	}
}

func TestCrashAfterTryOnceThenReboot(t *testing.T) {
	// Crash right after TryOnce: journal is trying, reboot follows.
	f := newF()
	m := newM(t, f)
	if err := m.save(Journal{Step: StepTrying, BootID: "a", Version: "1.2.3", Digest: dig, Old: SlotA, New: SlotB}); err != nil {
		t.Fatal(err)
	}
	f.open, f.pending = false, SlotB
	f.reboot(false)
	j, err := m.Resume(context.Background())
	if err != nil || j.Outcome != OutcomeConfirmed || f.def != SlotB {
		t.Fatal(j, err)
	}
}

func TestCrashSyncedBeforeSwitch(t *testing.T) {
	f := newF()
	m := newM(t, f)
	if err := m.save(Journal{Step: StepSynced, Version: "1.2.3", Digest: dig, Old: SlotA, New: SlotB}); err != nil {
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
	f := newF()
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

func TestConcurrentBeginsSyncOnce(t *testing.T) {
	for run := 0; run < 20; run++ {
		f := newF()
		dir := t.TempDir()
		var wg sync.WaitGroup
		errs := make([]error, 2)
		for i := range errs {
			wg.Add(1)
			go func() {
				defer wg.Done()
				errs[i] = newMIn(t, dir, f).Begin(context.Background(), "1.0", dig)
			}()
		}
		wg.Wait()
		f.mu.Lock()
		n := len(f.syncs)
		f.mu.Unlock()
		if n != 1 || (errs[0] == nil) == (errs[1] == nil) {
			t.Fatal(run, n, errs)
		}
	}
}

func TestJournalStrictness(t *testing.T) {
	f := newF()
	m := newM(t, f)
	for _, j := range []Journal{
		{Step: "weird"},
		{Step: StepDone, Version: "1", Digest: dig, Old: SlotA, New: SlotB},                                // done without outcome
		{Step: StepTrying, Version: "1", Digest: dig, Old: SlotA, New: SlotB},                              // no boot id
		{Step: StepRestore, Outcome: OutcomeRolledBack, Version: "1", Digest: dig, Old: SlotA, New: SlotB}, // restore without backup ref
		{Step: StepSynced, Outcome: OutcomeConfirmed, Version: "1", Digest: dig, Old: SlotA, New: SlotB},
	} {
		if err := m.save(j); err != nil {
			t.Fatal(err)
		}
		if _, err := m.Resume(context.Background()); err == nil {
			t.Fatal("bad journal accepted", j)
		}
		if err := m.Begin(context.Background(), "1.0", dig); err == nil {
			t.Fatal("begin on bad journal")
		}
	}
	// Trailing data after the JSON object is rejected.
	if err := m.save(Journal{Step: StepIdle}); err != nil {
		t.Fatal(err)
	}
	appendTo(t, m.path(), " {}")
	if _, err := m.Journal(); err == nil {
		t.Fatal("trailing data accepted")
	}
}

func appendTo(t *testing.T, p, s string) {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(p, append(b, s...), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestTryOnceAndClearBothFailKeepsIntakeClosed(t *testing.T) {
	f := newF()
	f.clearFails = true
	f.failAt = "tryonce"
	f.pending = ""
	m := newM(t, f)
	// TryOnce errors after arming: simulate by arming in the failing hook.
	f.onArm = true
	err := m.Begin(context.Background(), "1.0", dig)
	if err == nil || f.open {
		t.Fatal("must stay closed", err, f.open)
	}
	if j, _ := m.Journal(); j.Step != StepTrying {
		t.Fatal(j)
	}
	f.reboot(false)
	f.failAt, f.clearFails = "", false
	if j, err := m.Resume(context.Background()); err != nil || j.Outcome != OutcomeConfirmed {
		t.Fatal(j, err)
	}
}

func TestCancelledHealthCheckDecidesNothing(t *testing.T) {
	f := newF()
	m := newM(t, f)
	if err := m.Begin(context.Background(), "1.0", dig); err != nil {
		t.Fatal(err)
	}
	f.reboot(false)
	ctx, cancel := context.WithCancel(context.Background())
	f.healthFails = 99
	f.onCheck = cancel
	if _, err := m.Resume(ctx); err == nil || f.def != SlotA {
		t.Fatal(err, f.def)
	}
	if j, _ := m.Journal(); j.Step != StepTrying {
		t.Fatal(j)
	}
	f.onCheck, f.healthFails = nil, 0
	if j, err := m.Resume(context.Background()); err != nil || j.Outcome != OutcomeConfirmed {
		t.Fatal(j, err)
	}
}

func TestReconcileRunsWithIntakeClosed(t *testing.T) {
	f := newF()
	m := newM(t, f)
	if err := m.save(Journal{Step: StepReconcile, Outcome: OutcomeAborted, Version: "1", Digest: dig, Old: SlotA, New: SlotB}); err != nil {
		t.Fatal(err)
	}
	f.open = true // crashed after Open, before done
	if _, err := m.Resume(context.Background()); err != nil {
		t.Fatal(err)
	}
	ev := strings.Join(f.events, ",")
	if strings.Index(ev, "close") > strings.Index(ev, "reconcile") || strings.Index(ev, "close") < 0 {
		t.Fatal(ev)
	}
}

func TestJournalRejectsClosingBracketGarbage(t *testing.T) {
	m := newM(t, newF())
	for _, g := range []string{"}garbage", "]{}"} {
		if err := m.save(Journal{Step: StepIdle}); err != nil {
			t.Fatal(err)
		}
		appendTo(t, m.path(), g)
		if _, err := m.Journal(); err == nil {
			t.Fatal("accepted", g)
		}
	}
}

func TestFinishingNeverOpensIntakeOnTheWrongSlot(t *testing.T) {
	f := newF()
	f.healthFails = 99
	f.restoreErrs = 1
	m := newM(t, f)
	ctx := context.Background()
	if err := m.Begin(ctx, "1.2.3", dig); err != nil {
		t.Fatal(err)
	}
	f.reboot(false)
	if _, err := m.Resume(ctx); err != nil { // sick slot B: rollback wait
		t.Fatal(err)
	}
	f.reboot(false) // slot A again
	if _, err := m.Resume(ctx); err == nil || f.open {
		t.Fatal("restore failure must keep intake closed", err)
	}
	f.running = SlotB // sick slot picked in the boot menu
	if j, err := m.Resume(ctx); err == nil || f.open || f.restores != 0 {
		t.Fatal("must not restore or open on the wrong slot", j, err, f.open, f.restores)
	}
	f.running = SlotA
	if j, err := m.Resume(ctx); err != nil || j.Step != StepDone || !f.open || f.restores != 1 {
		t.Fatal(j, err)
	}
}

func TestEmptyBackupReferenceAborts(t *testing.T) {
	f := newF()
	m, err := New(t.TempDir(), Deps{Gate: f, Backup: emptyRef{backupAdapter{f}}, Slots: slotsAdapter{f}, Boot: f, Health: f, Reconciler: f})
	if err != nil {
		t.Fatal(err)
	}
	if err = m.Begin(context.Background(), "1.0", dig); err == nil || !f.open || len(f.syncs) != 0 {
		t.Fatal(err, f.open, f.syncs)
	}
}

type emptyRef struct{ backupAdapter }

func (emptyRef) Backup(context.Context) (string, error) { return "", nil }
