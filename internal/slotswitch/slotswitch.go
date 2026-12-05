// Package slotswitch is the A/B update state machine: journaled, resumable and
// fail-closed. It touches no devices itself; every effect is an interface.
package slotswitch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

type Slot string

const (
	SlotA Slot = "A"
	SlotB Slot = "B"
)

func (s Slot) Other() Slot {
	if s == SlotA {
		return SlotB
	}
	return SlotA
}

type Step string

const (
	StepIdle      Step = "idle"
	StepPreparing Step = "preparing"
	StepSynced    Step = "synced"
	StepTrying    Step = "trying"
	StepRollback  Step = "rollback"
	StepRestore   Step = "restore"
	StepReconcile Step = "reconcile"
	StepDone      Step = "done"
)

type Outcome string

const (
	OutcomeNone       Outcome = ""
	OutcomeConfirmed  Outcome = "confirmed"
	OutcomeRolledBack Outcome = "rolledback"
	OutcomeAborted    Outcome = "aborted"
)

// Gate controls job intake. Close must be durable across restarts.
type Gate interface {
	Close(ctx context.Context) error
	Drained(ctx context.Context) error
	Open(ctx context.Context) error
}

type StateBackup interface {
	Backup(ctx context.Context) (ref string, err error)
	Verify(ctx context.Context, ref string) error
	// Restore puts the verified backup back as the management state. It is called
	// on rollback with intake closed and the state owner stopped, and must be
	// idempotent: a retry after a crash restores the same backup again.
	Restore(ctx context.Context, ref string) error
}

type Slots interface {
	SyncInactive(ctx context.Context, slot Slot, version string) error
	Verify(ctx context.Context, slot Slot, digest string) error
}

type Boot interface {
	Running(ctx context.Context) (Slot, error)
	// Default is the slot a normal boot starts.
	Default(ctx context.Context) (Slot, error)
	// BootID changes with every system boot.
	BootID(ctx context.Context) (string, error)
	// Pending is the slot armed for a one-shot boot, or "" if none.
	Pending(ctx context.Context) (Slot, error)
	TryOnce(ctx context.Context, slot Slot) error
	ClearTry(ctx context.Context) error
	SetDefault(ctx context.Context, slot Slot) error
}

type Health interface {
	Check(ctx context.Context) error
}

type Reconciler interface {
	Reconcile(ctx context.Context) error
}

// Attempts and Wait govern the health check after the new slot started.
type Deps struct {
	HealthAttempts int
	HealthWait     time.Duration
	Gate           Gate
	Backup         StateBackup
	Slots          Slots
	Boot           Boot
	Health         Health
	Reconciler     Reconciler
}

type Journal struct {
	Step    Step    `json:"step"`
	Outcome Outcome `json:"outcome,omitempty"`
	Version string  `json:"version,omitempty"`
	Digest  string  `json:"digest,omitempty"`
	Old     Slot    `json:"old,omitempty"`
	New     Slot    `json:"new,omitempty"`
	Backup  string  `json:"backup,omitempty"`
	BootID  string  `json:"boot_id,omitempty"`
}

var (
	versionPattern = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z._+-]{0,63}$`)
	digestPattern  = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
)

// ErrBusy is returned by Begin while another update is in progress.
var ErrBusy = errors.New("slot switch already in progress")

type Machine struct {
	dir  string
	deps Deps
}

func New(dir string, deps Deps) (*Machine, error) {
	if dir == "" || deps.Gate == nil || deps.Backup == nil || deps.Slots == nil || deps.Boot == nil || deps.Health == nil || deps.Reconciler == nil {
		return nil, errors.New("slotswitch: incomplete configuration")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	return &Machine{dir: dir, deps: deps}, nil
}

func (m *Machine) path() string { return filepath.Join(m.dir, "journal.json") }

// Journal returns the stored state; a missing file means idle.
func (m *Machine) Journal() (Journal, error) {
	data, err := os.ReadFile(m.path())
	if os.IsNotExist(err) {
		return Journal{Step: StepIdle}, nil
	}
	if err != nil {
		return Journal{}, err
	}
	var j Journal
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var extra json.RawMessage
	if err = dec.Decode(&j); err != nil || dec.Decode(&extra) != io.EOF || !j.valid() {
		return Journal{}, errors.New("slotswitch: invalid journal")
	}
	return j, nil
}

func (j Journal) valid() bool {
	switch j.Step {
	case StepIdle:
		return true
	case StepPreparing, StepSynced, StepTrying, StepRollback, StepRestore, StepReconcile, StepDone:
	default:
		return false
	}
	if !versionPattern.MatchString(j.Version) || !digestPattern.MatchString(j.Digest) {
		return false
	}
	if (j.Old != SlotA && j.Old != SlotB) || j.New != j.Old.Other() {
		return false
	}
	switch j.Step {
	case StepPreparing, StepSynced:
		return j.Outcome == OutcomeNone
	case StepTrying:
		return j.Outcome == OutcomeNone && j.BootID != ""
	case StepRollback:
		return j.Outcome == OutcomeRolledBack
	case StepRestore:
		return j.Outcome == OutcomeRolledBack && j.Backup != ""
	default:
		return j.Outcome != OutcomeNone
	}
}

func (m *Machine) save(j Journal) error {
	data, err := json.Marshal(j)
	if err != nil {
		return err
	}
	tmp := m.path() + ".new"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	if err = os.Rename(tmp, m.path()); err != nil {
		return err
	}
	d, err := os.Open(m.dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

// Begin runs steps 1-4. On success the caller reboots and calls Resume. Any
// failure after the gate is closed leaves intake closed until it is reconciled.
func (m *Machine) Begin(ctx context.Context, version, digest string) error {
	if !versionPattern.MatchString(version) || !digestPattern.MatchString(digest) {
		return errors.New("slotswitch: invalid version or digest")
	}
	unlock, err := m.lock()
	if err != nil {
		return err
	}
	defer unlock()
	cur, err := m.Journal()
	if err != nil {
		return err
	}
	if cur.Step != StepIdle && cur.Step != StepDone {
		return ErrBusy
	}
	running, err := m.deps.Boot.Running(ctx)
	if err != nil {
		return err
	}
	def, err := m.deps.Boot.Default(ctx)
	if err != nil {
		return err
	}
	// Only the confirmed default slot may be the "old" slot, so the one good
	// slot is never the sync target.
	if (running != SlotA && running != SlotB) || running != def {
		return errors.New("slotswitch: running slot is not the confirmed default slot")
	}
	if pend, perr := m.deps.Boot.Pending(ctx); perr != nil || pend != "" {
		return errors.New("slotswitch: a one-shot boot is already armed")
	}
	j := Journal{Step: StepPreparing, Version: version, Digest: digest, Old: running, New: running.Other()}
	if err = m.save(j); err != nil {
		return err
	}
	if err = m.deps.Gate.Close(ctx); err != nil {
		return m.abort(ctx, j, err)
	}
	if err = m.deps.Gate.Drained(ctx); err != nil {
		return m.abort(ctx, j, err)
	}
	ref, err := m.deps.Backup.Backup(ctx)
	if err == nil {
		err = m.deps.Backup.Verify(ctx, ref)
	}
	if err != nil {
		return m.abort(ctx, j, fmt.Errorf("state backup: %w", err))
	}
	if ref == "" {
		return m.abort(ctx, j, errors.New("state backup returned no reference"))
	}
	j.Backup = ref
	if err = m.deps.Slots.SyncInactive(ctx, j.New, version); err == nil {
		err = m.deps.Slots.Verify(ctx, j.New, digest)
	}
	if err != nil {
		return m.abort(ctx, j, fmt.Errorf("inactive slot: %w", err))
	}
	j.Step = StepSynced
	if err = m.save(j); err != nil {
		return err
	}
	bootID, err := m.deps.Boot.BootID(ctx)
	if err != nil || bootID == "" {
		return m.abort(ctx, j, errors.New("boot id unavailable"))
	}
	// Journal first: a crash after TryOnce must find "trying", not "synced".
	j.Step, j.BootID = StepTrying, bootID
	if err = m.save(j); err != nil {
		return err
	}
	if err = m.deps.Boot.TryOnce(ctx, j.New); err != nil {
		clearErr := m.deps.Boot.ClearTry(ctx)
		pend, perr := m.deps.Boot.Pending(ctx)
		if clearErr != nil || perr != nil || pend != "" {
			// The one-shot boot may be armed: stay closed, journal stays trying.
			return fmt.Errorf("bootloader: one-shot boot state unclear, intake stays closed: %w", errors.Join(err, clearErr, perr))
		}
		return m.abort(ctx, j, fmt.Errorf("bootloader: %w", err))
	}
	return nil
}

// abort ends an update that never switched slots: reconcile, then reopen.
func (m *Machine) abort(ctx context.Context, j Journal, cause error) error {
	j.Step, j.Outcome, j.BootID = StepReconcile, OutcomeAborted, ""
	if err := m.save(j); err != nil {
		return errors.Join(cause, err)
	}
	return errors.Join(cause, m.finish(ctx, j))
}

func (m *Machine) healthy(ctx context.Context) bool {
	n, wait := m.deps.HealthAttempts, m.deps.HealthWait
	if n < 1 {
		n = 3
	}
	if wait <= 0 {
		wait = 5 * time.Second
	}
	for k := 0; k < n; k++ {
		if m.deps.Health.Check(ctx) == nil {
			return true
		}
		if k < n-1 {
			select {
			case <-ctx.Done():
				return false
			case <-time.After(wait):
			}
		}
	}
	return false
}

// Resume is idempotent; call it at every service start and after the reboot.
// While the decision needs a reboot it returns the journal unchanged, with
// intake still closed.
func (m *Machine) Resume(ctx context.Context) (Journal, error) {
	unlock, err := m.lock()
	if err != nil {
		return Journal{}, err
	}
	defer unlock()
	j, err := m.Journal()
	if err != nil {
		return j, err
	}
	running, err := m.deps.Boot.Running(ctx)
	if err != nil {
		return j, err
	}
	switch j.Step {
	case StepIdle, StepDone:
		return j, nil
	case StepPreparing, StepSynced:
		// The one-shot boot was never armed. Old slot must still run.
		if running != j.Old {
			return j, errors.New("slotswitch: unexpected running slot before switch; intake stays closed")
		}
		if err = m.deps.Boot.ClearTry(ctx); err != nil {
			return j, err
		}
		j.Step, j.Outcome, j.BootID = StepReconcile, OutcomeAborted, ""
		if err = m.save(j); err != nil {
			return j, err
		}
	case StepTrying:
		bootID, berr := m.deps.Boot.BootID(ctx)
		if berr != nil {
			return j, berr
		}
		if bootID == j.BootID {
			// No reboot since Begin: decide nothing while the attempt is armed.
			pend, perr := m.deps.Boot.Pending(ctx)
			if perr != nil {
				return j, perr
			}
			if pend == j.New && running == j.Old {
				return j, nil
			}
			if running != j.Old {
				return j, errors.New("slotswitch: unexpected running slot; intake stays closed")
			}
			// Crash before TryOnce took effect: nothing armed, abort safely.
			if err = m.deps.Boot.ClearTry(ctx); err != nil {
				return j, err
			}
			j.Step, j.Outcome, j.BootID = StepReconcile, OutcomeAborted, ""
			if err = m.save(j); err != nil {
				return j, err
			}
			break
		}
		ok := running == j.New && m.healthy(ctx)
		if running == j.New && !ok && ctx.Err() != nil {
			return j, ctx.Err() // cancelled mid-check: decide nothing
		}
		switch {
		case ok:
			if err = m.deps.Boot.SetDefault(ctx, j.New); err != nil {
				return j, fmt.Errorf("confirm default slot: %w", err)
			}
			j.Step, j.Outcome = StepReconcile, OutcomeConfirmed
		case running == j.New:
			// Sick new slot: make the old one default; intake stays closed
			// until the old slot actually runs again.
			if err = errors.Join(m.deps.Boot.ClearTry(ctx), m.deps.Boot.SetDefault(ctx, j.Old)); err != nil {
				return j, fmt.Errorf("rollback default slot: %w", err)
			}
			j.Step, j.Outcome = StepRollback, OutcomeRolledBack
		case running == j.Old:
			// Start failure: the one-shot attempt fell back to the old slot.
			if err = errors.Join(m.deps.Boot.ClearTry(ctx), m.deps.Boot.SetDefault(ctx, j.Old)); err != nil {
				return j, fmt.Errorf("rollback default slot: %w", err)
			}
			j.Step, j.Outcome = StepRestore, OutcomeRolledBack
		default:
			return j, errors.New("slotswitch: unknown running slot")
		}
		if err = m.save(j); err != nil {
			return j, err
		}
		if j.Step == StepRollback {
			return j, nil
		}
	case StepRollback:
		if running != j.Old {
			return j, nil // still the sick slot: wait for the reboot
		}
		j.Step = StepRestore
		if err = m.save(j); err != nil {
			return j, err
		}
	case StepRestore, StepReconcile:
	}
	// Past the switch decision, only finish on the slot that outcome belongs to.
	if j.Step == StepRestore || j.Step == StepReconcile {
		want := j.Old
		if j.Outcome == OutcomeConfirmed {
			want = j.New
		}
		if running != want {
			return j, errors.New("slotswitch: unexpected running slot while finishing; intake stays closed")
		}
	}
	if j.Step == StepRestore {
		// The old slot runs again and intake is closed: put the pre-update
		// management state back, because the new version may have migrated it.
		if err = m.deps.Backup.Restore(ctx, j.Backup); err != nil {
			return j, fmt.Errorf("restore management state (intake stays closed): %w", err)
		}
		j.Step = StepReconcile
		if err = m.save(j); err != nil {
			return j, err
		}
	}
	if err = m.finish(ctx, j); err != nil {
		return j, err
	}
	return m.Journal()
}

// finish reconciles native points, then reopens intake and records done.
func (m *Machine) finish(ctx context.Context, j Journal) error {
	// A crash after Open and before "done" must not reconcile with intake open.
	if err := m.deps.Gate.Close(ctx); err != nil {
		return fmt.Errorf("close intake before reconcile: %w", err)
	}
	if err := m.deps.Reconciler.Reconcile(ctx); err != nil {
		return fmt.Errorf("reconcile (intake stays closed): %w", err)
	}
	if err := m.deps.Gate.Open(ctx); err != nil {
		return fmt.Errorf("open intake: %w", err)
	}
	j.Step = StepDone
	return m.save(j)
}
