package server

import (
	"testing"
	"time"

	"ur-backupos/internal/state"
)

func TestPlanRunNamesOneState(t *testing.T) {
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	plan := state.Policy{ID: "laptop", SourceID: "laptop", TargetID: "pool-laptop"}
	ready := func() planRunFacts {
		return planRunFacts{Now: now, Known: true, Plans: &PlanStatus{Phase: PlansActive, Active: []string{"laptop"}}, Agents: map[string]bool{"laptop": true}, Present: map[string]bool{"laptop": true},
			Schedules: []state.Schedule{{ID: "other", PolicyID: "other", Zone: "UTC", Hour: 13}, {ID: "laptop", PolicyID: "laptop", Zone: "Europe/Berlin", Hour: 2}}}
	}
	next := time.Date(2026, 12, 28, 1, 0, 0, 0, time.UTC)
	job := func(id, kind, st string) state.Job {
		return state.Job{ID: id, PolicyID: "laptop", Kind: kind, State: st}
	}
	for name, c := range map[string]struct {
		change func(*planRunFacts)
		want   PlanRun
	}{
		"next run":          {func(f *planRunFacts) {}, PlanRun{State: PlanNext, Next: next}},
		"later today":       {func(f *planRunFacts) { f.Schedules[1].Hour = 23 }, PlanRun{State: PlanNext, Next: now.Add(10 * time.Hour)}},
		"manual":            {func(f *planRunFacts) { f.Schedules = f.Schedules[:1] }, PlanRun{State: PlanManual}},
		"running":           {func(f *planRunFacts) { f.Jobs = []state.Job{job("j", "backup", "running")} }, PlanRun{State: PlanRuns, JobID: "j"}},
		"restore is no run": {func(f *planRunFacts) { f.Jobs = []state.Job{job("j", "restore", "running")} }, PlanRun{State: PlanNext, Next: next}},
		"unresolved": {func(f *planRunFacts) {
			f.Jobs = []state.Job{job("a", "backup", "running"), job("j", "restore", "reconciling")}
		}, PlanRun{State: PlanMissing, Gap: GapUnresolved, JobID: "j"}},
		"recovery":          {func(f *planRunFacts) { f.Recovery = true }, PlanRun{State: PlanMissing, Gap: GapRecovery}},
		"no bundles":        {func(f *planRunFacts) { f.Plans = nil }, PlanRun{State: PlanMissing, Gap: GapNotSetUp}},
		"not set up":        {func(f *planRunFacts) { f.Plans.Active = nil }, PlanRun{State: PlanMissing, Gap: GapNotSetUp}},
		"no pool":           {func(f *planRunFacts) { f.Plans.Active, f.NoPool = nil, true }, PlanRun{State: PlanMissing, Gap: GapNoPool}},
		"new":               {func(f *planRunFacts) { f.Plans.New, f.Plans.Active = []string{"laptop"}, nil }, PlanRun{State: PlanMissing, Gap: GapTakingOver}},
		"pending":           {func(f *planRunFacts) { f.Plans.Phase = PlansPending }, PlanRun{State: PlanMissing, Gap: GapTakingOver}},
		"waiting":           {func(f *planRunFacts) { f.Plans.Phase = PlansWaiting }, PlanRun{State: PlanMissing, Gap: GapStorage}},
		"stopped":           {func(f *planRunFacts) { f.Plans.Phase = PlansStopped }, PlanRun{State: PlanMissing, Gap: GapStopped}},
		"unknown phase":     {func(f *planRunFacts) { f.Plans.Phase = "" }, PlanRun{State: PlanMissing, Gap: GapStorage}},
		"blocked":           {func(f *planRunFacts) { f.Plans.Blocked = []BlockedPlan{{ID: "laptop", Reason: PlanDamaged}} }, PlanRun{State: PlanMissing, Gap: GapBlocked, Reason: PlanDamaged}},
		"all blocked":       {func(f *planRunFacts) { f.Plans.Blocked = []BlockedPlan{{Reason: PlanTooMany}} }, PlanRun{State: PlanMissing, Gap: GapBlocked, Reason: PlanTooMany}},
		"other blocked":     {func(f *planRunFacts) { f.Plans.Blocked = []BlockedPlan{{ID: "other", Reason: PlanDamaged}} }, PlanRun{State: PlanNext, Next: next}},
		"revoked agent":     {func(f *planRunFacts) { f.Agents = nil }, PlanRun{State: PlanMissing, Gap: GapAgent}},
		"agent not visible": {func(f *planRunFacts) { f.Agents, f.Known, f.Present = nil, false, nil }, PlanRun{State: PlanMissing, Gap: GapAgentUnknown}},
		"agent seen":        {func(f *planRunFacts) { f.Agents, f.Known = nil, false }, PlanRun{State: PlanNext, Next: next}},
		"computer away":     {func(f *planRunFacts) { f.Present, f.Jobs = nil, []state.Job{job("j", "backup", "queued")} }, PlanRun{State: PlanMissing, Gap: GapAway, JobID: "j"}},
		"away, nothing due": {func(f *planRunFacts) { f.Present = nil }, PlanRun{State: PlanNext, Next: next}},
		"server profile":    {func(f *planRunFacts) { f.Plans, f.Agents, f.Local = nil, nil, map[string]bool{"laptop": true} }, PlanRun{State: PlanNext, Next: next}},
		"agent profile":     {func(f *planRunFacts) { f.Plans, f.Agents, f.Remote = nil, nil, map[string]bool{"laptop": true} }, PlanRun{State: PlanMissing, Gap: GapAgent}},
		"job pool": {func(f *planRunFacts) {
			f.Pools = []state.JobPool{{ID: "night", Zone: "UTC", Hour: 22, WindowMinutes: 60, MaxParallel: 1, CPU: 80, Memory: 80, IOPressure: 20, NetworkMbps: 100, StartGapSeconds: 5, PolicyIDs: []string{"laptop"}}}
		}, PlanRun{State: PlanNext, Next: now.Add(10 * time.Hour)}},
		"open job pool": {func(f *planRunFacts) {
			f.Pools = []state.JobPool{{ID: "noon", Zone: "UTC", Hour: 11, WindowMinutes: 120, MaxParallel: 1, CPU: 80, Memory: 80, IOPressure: 20, NetworkMbps: 100, StartGapSeconds: 5, PolicyIDs: []string{"laptop"}}}
		}, PlanRun{State: PlanNext, Next: now.Add(23 * time.Hour)}},
	} {
		f := ready()
		c.change(&f)
		if got := planRun(plan, f); got != c.want {
			t.Errorf("%s: got %+v, want %+v", name, got, c.want)
		}
	}
}
