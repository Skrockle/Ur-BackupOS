package server

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"ur-backupos/internal/nativeexec"
	native "ur-backupos/internal/restic"
	"ur-backupos/internal/state"
)

// After an update with another restic, existing plans first keep their own
// programs. Once the update is confirmed each plan moves to the current ones
// (docs/architecture/2026-12-27-engine-succession.md).

// engineSuccessor is implemented by the native restore owner.
type engineSuccessor interface {
	PrepareSuccessor(ctx context.Context, engine, launcher, launcherDigest string, record func() error) error
}

type planLift struct {
	policy string
	owner  engineSuccessor
}

const (
	// applianceActor records what the device does by itself.
	applianceActor = "appliance"
	liftSubject    = "plan-engine"
)

func outdatedPlans(c AgentPlans, s *planServices) (out []planLift) {
	for i, r := range s.records {
		if owner, ok := s.restores[i].(engineSuccessor); ok && c.programs(r).Outdated() {
			out = append(out, planLift{r.PolicyID, owner})
		}
	}
	return out
}

// lift prepares the new record of every outdated plan and asks for the restart
// that puts it in place. Plans it cannot move keep running as they are.
func (o *agentPlanOwner) lift(ctx context.Context) {
	left := o.lifts
	for len(left) > 0 {
		pause := o.liftPause
		// An execution without a result would hold up the restart, and with it
		// every job, for as long as it stays open.
		if idle, err := o.store.Idle(ctx); err != nil || !idle || o.trial != nil && o.trial() {
			pause /= 10
		} else {
			var again []planLift
			for _, l := range left {
				err := o.liftPlan(ctx, l)
				if ctx.Err() != nil {
					return
				}
				if err == nil {
					o.restart(l.policy)
					continue
				}
				fmt.Fprintf(os.Stderr, "server: plan %s keeps its restic version: %v\n", l.policy, err)
				if !errors.Is(err, native.ErrSuccessorWaits) {
					again = append(again, l)
				}
			}
			left = again
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(pause):
		}
	}
}

func (o *agentPlanOwner) liftPlan(ctx context.Context, l planLift) error {
	// No restart while a bundle is written, and no bundle while this decides.
	o.create.Lock()
	defer o.create.Unlock()
	engine, launcher, digest, err := o.current(*o.cfg.AgentPlans)
	if err != nil {
		return err
	}
	return l.owner.PrepareSuccessor(ctx, engine, launcher, digest, func() error {
		return o.store.CompleteSystemChange(ctx, applianceActor, state.SystemChange{Subject: liftSubject, Detail: l.policy}, true, time.Now().UTC())
	})
}

// installCurrent puts the programs of this release beside those of older plans.
func installCurrent(c AgentPlans) (engine, launcher, digest string, err error) {
	if digest, err = c.launcherDigest(); err != nil {
		return "", "", "", err
	}
	err = errors.Join(c.installTool(engineProgram, "restic", nativeexec.ResticLinuxAMD64Digest), c.installTool(launcherProgram, launcherProgram, digest))
	return c.engine(), c.tool(launcherProgram, digest), digest, err
}
