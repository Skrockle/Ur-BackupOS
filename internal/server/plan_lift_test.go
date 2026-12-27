package server

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	native "ur-backupos/internal/restic"
	"ur-backupos/internal/state"
)

type modelSuccessor struct {
	calls atomic.Int32
	fail  func(call int32) error
}

func (m *modelSuccessor) PrepareSuccessor(_ context.Context, _, _, _ string, record func() error) error {
	if err := m.fail(m.calls.Add(1)); err != nil {
		return err
	}
	return record()
}

func liftOwner(t *testing.T, fail func(int32) error) (*planFixture, *agentPlanOwner, *modelSuccessor) {
	t.Helper()
	f := newPlanFixture(t, "a")
	f.create(t, "a")
	o := f.owner(t)
	m := &modelSuccessor{fail: fail}
	o.lifts, o.liftPause = []planLift{{"a", m}}, 50*time.Millisecond
	o.current = func(AgentPlans) (string, string, string, error) { return "", "", "", nil }
	return f, o, m
}

func liftEvents(t *testing.T, s *state.Store) (n int) {
	t.Helper()
	events, err := s.VaultAudit(context.Background(), state.LocalVaultCaller())
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		if e.Subject == liftSubject && e.JobID == "a" && e.Actor == applianceActor {
			n++
		}
	}
	return n
}

func TestOutdatedPlanMovesOnceTheUpdateIsConfirmed(t *testing.T) {
	f, o, m := liftOwner(t, func(call int32) error {
		if call == 1 {
			return errors.New("storage is slow")
		}
		return nil
	})
	var trial atomic.Bool
	trial.Store(true)
	o.trial = trial.Load
	done := startPlans(t, o)
	waitPhase(t, o, PlansActive)
	time.Sleep(100 * time.Millisecond)
	if m.calls.Load() != 0 {
		t.Fatal("changed during the trial")
	}
	trial.Store(false)
	select {
	case err := <-done:
		if !errors.Is(err, ErrRestart) {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no restart")
	}
	if m.calls.Load() != 2 || liftEvents(t, f.store) != 1 {
		t.Fatal(m.calls.Load(), liftEvents(t, f.store))
	}
}

// A record that the start did not accept must not restart the server for ever.
func TestRefusedRecordCausesNoRestart(t *testing.T) {
	f, o, m := liftOwner(t, func(int32) error { return native.ErrSuccessorWaits })
	done := startPlans(t, o)
	waitPhase(t, o, PlansActive)
	select {
	case err := <-done:
		t.Fatal(err)
	case <-time.After(300 * time.Millisecond):
	}
	if m.calls.Load() != 1 || liftEvents(t, f.store) != 0 {
		t.Fatal(m.calls.Load())
	}
}
