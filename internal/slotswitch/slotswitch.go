// Package slotswitch is the A/B update state machine: journaled, resumable and
// fail-closed. It touches no devices itself; every effect is an interface.
package slotswitch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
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
}

type Slots interface {
	SyncInactive(ctx context.Context, slot Slot, version string) error
	Verify(ctx context.Context, slot Slot, digest string) error
}

type Boot interface {
	Running(ctx context.Context) (Slot, error)
	TryOnce(ctx context.Context, slot Slot) error
	SetDefault(ctx context.Context, slot Slot) error
}

type Health interface {
	Check(ctx context.Context) error
}

type Reconciler interface {
	Reconcile(ctx context.Context) error
}

type Deps struct {
	Gate       Gate
	Backup     StateBackup
	Slots      Slots
	Boot       Boot
	Health     Health
	Reconciler Reconciler
}

type Journal struct {
	Step    Step    `json:"step"`
	Outcome Outcome `json:"outcome,omitempty"`
	Version string  `json:"version,omitempty"`
	Digest  string  `json:"digest,omitempty"`
	Old     Slot    `json:"old,omitempty"`
	New     Slot    `json:"new,omitempty"`
	Backup  string  `json:"backup,omitempty"`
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
	if err = dec.Decode(&j); err != nil || !j.valid() {
		return Journal{}, errors.New("slotswitch: invalid journal")
	}
	return j, nil
}

func (j Journal) valid() bool {
	switch j.Step {
	case StepIdle:
		return true
	case StepPreparing, StepSynced, StepTrying, StepReconcile, StepDone:
	default:
		return false
	}
	if !versionPattern.MatchString(j.Version) || !digestPattern.MatchString(j.Digest) {
		return false
	}
	if (j.Old != SlotA && j.Old != SlotB) || j.New != j.Old.Other() {
		return false
	}
	switch j.Outcome {
	case OutcomeNone, OutcomeConfirmed, OutcomeRolledBack, OutcomeAborted:
	default:
		return false
	}
	return true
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
// failure after the gate is closed leaves intake closed until Resume reconciles.
func (m *Machine) Begin(ctx context.Context, version, digest string) error {
	if !versionPattern.MatchString(version) || !digestPattern.MatchString(digest) {
		return errors.New("slotswitch: invalid version or digest")
	}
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
	if running != SlotA && running != SlotB {
		return errors.New("slotswitch: unknown running slot")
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
	if err = m.deps.Boot.TryOnce(ctx, j.New); err != nil {
		return m.abort(ctx, j, fmt.Errorf("bootloader: %w", err))
	}
	j.Step = StepTrying
	return m.save(j)
}

// abort ends an update that never switched slots: reconcile, then reopen.
func (m *Machine) abort(ctx context.Context, j Journal, cause error) error {
	j.Step, j.Outcome = StepReconcile, OutcomeAborted
	if err := m.save(j); err != nil {
		return errors.Join(cause, err)
	}
	return errors.Join(cause, m.finish(ctx, j))
}

// Resume is idempotent; call it at every start and after Begin's reboot.
func (m *Machine) Resume(ctx context.Context) (Journal, error) {
	j, err := m.Journal()
	if err != nil {
		return j, err
	}
	switch j.Step {
	case StepIdle, StepDone:
		return j, nil
	case StepPreparing, StepSynced:
		// Never reached the bootloader switch. Old slot must still run.
		running, rerr := m.deps.Boot.Running(ctx)
		if rerr != nil || running != j.Old {
			return j, errors.New("slotswitch: unexpected running slot before switch; intake stays closed")
		}
		j.Step, j.Outcome = StepReconcile, OutcomeAborted
		if err = m.save(j); err != nil {
			return j, err
		}
	case StepTrying:
		running, rerr := m.deps.Boot.Running(ctx)
		if rerr != nil {
			return j, rerr
		}
		switch {
		case running == j.New && m.deps.Health.Check(ctx) == nil:
			if err = m.deps.Boot.SetDefault(ctx, j.New); err != nil {
				return j, fmt.Errorf("confirm default slot: %w", err)
			}
			j.Outcome = OutcomeConfirmed
		case running == j.New:
			// Unhealthy new slot: make the old one default and let the caller reboot.
			if err = m.deps.Boot.SetDefault(ctx, j.Old); err != nil {
				return j, fmt.Errorf("rollback default slot: %w", err)
			}
			j.Outcome = OutcomeRolledBack
		case running == j.Old:
			// Start failure: the one-shot attempt fell back to the old slot.
			if err = m.deps.Boot.SetDefault(ctx, j.Old); err != nil {
				return j, fmt.Errorf("rollback default slot: %w", err)
			}
			j.Outcome = OutcomeRolledBack
		default:
			return j, errors.New("slotswitch: unknown running slot")
		}
		j.Step = StepReconcile
		if err = m.save(j); err != nil {
			return j, err
		}
	case StepReconcile:
	}
	err = m.finish(ctx, j)
	if err == nil {
		j, _ = m.Journal()
	}
	return j, err
}

// finish reconciles native points, then reopens intake and records done.
func (m *Machine) finish(ctx context.Context, j Journal) error {
	if err := m.deps.Reconciler.Reconcile(ctx); err != nil {
		return fmt.Errorf("reconcile (intake stays closed): %w", err)
	}
	if err := m.deps.Gate.Open(ctx); err != nil {
		return fmt.Errorf("open intake: %w", err)
	}
	j.Step = StepDone
	return m.save(j)
}
