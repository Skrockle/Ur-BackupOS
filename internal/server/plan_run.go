package server

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/state"
)

// PlanRunState answers one question about a backup plan: what happens next?
type PlanRunState string

const (
	PlanRuns    PlanRunState = "running" // JobID is backing up now
	PlanNext    PlanRunState = "next"    // Next is the following run
	PlanManual  PlanRunState = "manual"  // executable, but only on request
	PlanMissing PlanRunState = "missing" // Gap says what keeps it from running
)

// PlanGap is the first thing that keeps a plan from running.
type PlanGap string

const (
	GapRecovery     PlanGap = "recovery"
	GapUnresolved   PlanGap = "unresolved" // JobID needs reconciliation
	GapNoPool       PlanGap = "no-pool"
	GapNotSetUp     PlanGap = "not-set-up"
	GapTakingOver   PlanGap = "taking-over"
	GapStorage      PlanGap = "storage"
	GapStopped      PlanGap = "stopped"
	GapBlocked      PlanGap = "blocked" // Reason says why
	GapAgent        PlanGap = "agent"
	GapAgentUnknown PlanGap = "agent-unknown" // the viewer may not list identities
	GapAway         PlanGap = "away"          // JobID waits for a silent computer
)

type PlanRun struct {
	State  PlanRunState
	Next   time.Time
	Gap    PlanGap
	Reason PlanReason
	JobID  string
}

// planRunFacts is everything planRun may use; it reads nothing itself.
type planRunFacts struct {
	Now       time.Time
	Recovery  bool
	NoPool    bool
	Plans     *PlanStatus     // nil without plan bundles
	Local     map[string]bool // plans of a server profile without agent
	Remote    map[string]bool // plans of the separate agent profile
	Agents    map[string]bool // sources with a connected agent
	Known     bool            // Agents is complete: a source not listed has none
	Present   map[string]bool
	Outdated  map[string]bool // plans whose computer has an older agent
	Jobs      []state.Job
	Schedules []state.Schedule
	Pools     []state.JobPool
}

// planRun is independent of any page. It never reports a next run for a plan
// that this server does not execute.
func planRun(p state.Policy, f planRunFacts) PlanRun {
	missing := func(gap PlanGap) PlanRun { return PlanRun{State: PlanMissing, Gap: gap} }
	if f.Recovery {
		return missing(GapRecovery)
	}
	var running, waiting string
	for _, j := range f.Jobs {
		if j.PolicyID != p.ID {
			continue
		}
		switch {
		case j.State == "reconciling":
			return PlanRun{State: PlanMissing, Gap: GapUnresolved, JobID: j.ID}
		case j.Kind == "backup" && j.State == "running":
			running = j.ID
		case j.Kind == "backup" && j.State == "queued":
			waiting = j.ID
		}
	}
	if running != "" {
		return PlanRun{State: PlanRuns, JobID: running}
	}
	bundled := false
	if !f.Local[p.ID] && !f.Remote[p.ID] {
		if gap, reason := bundleGap(p.ID, f); gap != "" {
			return PlanRun{State: PlanMissing, Gap: gap, Reason: reason}
		}
		bundled = true
	}
	if !f.Local[p.ID] {
		switch {
		case f.Agents[p.SourceID]:
		case f.Known:
			return missing(GapAgent)
		case !f.Present[p.ID]:
			return missing(GapAgentUnknown)
		}
	}
	if bundled && waiting != "" && !f.Present[p.ID] {
		return PlanRun{State: PlanMissing, Gap: GapAway, JobID: waiting}
	}
	if next := nextRun(p.ID, f); !next.IsZero() {
		return PlanRun{State: PlanNext, Next: next}
	}
	return PlanRun{State: PlanManual}
}

func bundleGap(id string, f planRunFacts) (PlanGap, PlanReason) {
	s := f.Plans
	if s != nil {
		if contains(s.New, id) {
			return GapTakingOver, ""
		}
		for _, b := range append(append([]BlockedPlan(nil), s.Blocked...), s.Held...) {
			if b.ID == id || b.ID == "" {
				return GapBlocked, b.Reason
			}
		}
	}
	if f.NoPool {
		return GapNoPool, ""
	}
	if s == nil || !contains(s.Active, id) {
		return GapNotSetUp, ""
	}
	switch s.Phase {
	case PlansActive:
		return "", ""
	case PlansPending:
		return GapTakingOver, ""
	case PlansStopped:
		return GapStopped, ""
	}
	return GapStorage, ""
}

// nextRun is the next start of the pool or, without one, of the schedules.
func nextRun(policy string, f planRunFacts) time.Time {
	var next time.Time
	earlier := func(at time.Time) {
		if next.IsZero() || at.Before(next) {
			next = at
		}
	}
	for _, pool := range f.Pools {
		if contains(pool.PolicyIDs, policy) {
			w, err := pool.Window(f.Now)
			if err == nil && w.Open { // this window's job exists already
				w, err = pool.Window(w.End)
			}
			if err == nil {
				earlier(w.Start)
			}
			return next
		}
	}
	for _, s := range f.Schedules {
		if s.PolicyID != policy {
			continue
		}
		loc, err := time.LoadLocation(s.Zone)
		if err != nil {
			continue
		}
		day, _ := time.Parse("2006-01-02", f.Now.In(loc).Format("2006-01-02"))
		for i := 0; i < 3; i++ {
			if at, err := s.DueOn(day.AddDate(0, 0, i).Format("2006-01-02")); err == nil && at.After(f.Now) {
				earlier(at)
				break
			}
		}
	}
	return next
}

// planRunFacts reads the current state once for any number of plans. c limits
// what the viewer may learn about agents.
func (b *browserUI) planRunFacts(ctx context.Context, c state.VaultCaller, jobs []state.Job, schedules []state.Schedule, pools []state.JobPool) planRunFacts {
	f := planRunFacts{Now: time.Now(), Recovery: b.recovery, NoPool: b.noPool(), Local: b.localPlans, Remote: b.remotePlans, Agents: map[string]bool{}, Present: map[string]bool{}, Outdated: map[string]bool{}, Jobs: jobs, Schedules: schedules, Pools: pools}
	if b.plans != nil {
		s := b.plans.status()
		f.Plans = &s
		for _, id := range s.Active {
			if d := b.plans.services.dispatch; d != nil {
				f.Present[id], f.Outdated[id] = d.isPresent(id), d.outdated(id)
			}
		}
	}
	for _, p := range b.bindings {
		if p.Role == access.Agent {
			for _, s := range p.SourceIDs {
				f.Agents[s] = true
			}
		}
	}
	if ids, err := b.store.ListIdentities(ctx, c); err == nil && b.managed {
		f.Known = true
		for _, m := range ids {
			if m.Role != access.Agent || m.State != "active" {
				continue
			}
			for _, s := range m.SourceIDs {
				f.Agents[s] = true
			}
		}
	}
	return f
}

// noPool is true only when this appliance certainly has no storage pool: the
// storage service writes its CA when the pool is created.
func (b *browserUI) noPool() bool {
	if b.poolCA == "" {
		return false
	}
	_, err := os.Lstat(b.poolCA)
	return errors.Is(err, fs.ErrNotExist)
}
