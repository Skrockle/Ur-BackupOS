package server

import (
	"testing"
	"time"
	"ur-backupos/internal/access"
	"ur-backupos/internal/state"
)

func TestOverviewCountsOnlyVisibleJobsAndArchiveResources(t *testing.T) {
	snapshot := state.Snapshot{Policies: []state.Policy{{ID: "own", SourceID: "alpha", TargetID: "alpha"}, {ID: "foreign", SourceID: "hidden", TargetID: "hidden"}}}
	for _, status := range []string{"queued", "running", "failed", "reconciling", "succeeded", "queued"} {
		snapshot.Jobs = append(snapshot.Jobs, state.Job{ID: "own-" + status, PolicyID: "own", State: status})
		snapshot.Jobs = append(snapshot.Jobs, state.Job{ID: "hidden-" + status, PolicyID: "foreign", State: status})
	}
	snapshot.Jobs = append(snapshot.Jobs, state.Job{ID: "archive-hidden", PolicyID: "own", State: "running", Kind: "archive", ArchiveTargetID: "hidden"})
	principal := access.Principal{ID: "operator", Role: access.BackupOperator, SourceIDs: []string{"alpha"}, RepositoryIDs: []string{"alpha"}}
	summary := summarizeBrowserSnapshot(snapshot, principal)
	if summary.Active != 1 || summary.Queued != 2 || summary.Attention != 2 || summary.Sources != 1 || summary.Repositories != 1 || len(summary.Jobs) != 5 {
		t.Fatalf("scope leak or incorrect counts: %+v", summary)
	}
	for _, row := range summary.Jobs {
		if row.Cells[3] != "alpha" {
			t.Fatal("foreign source")
		}
	}
	summary = summarizeBrowserSnapshot(snapshot, access.Principal{ID: "admin", Role: access.Administrator})
	if summary.Active != 3 || summary.Queued != 4 || summary.Attention != 4 || summary.Sources != 2 || summary.Repositories != 2 {
		t.Fatalf("administrator counts: %+v", summary)
	}
	principal.Role = access.Scraper
	summary = summarizeBrowserSnapshot(snapshot, principal)
	if summary.Active != 0 || summary.Sources != 0 || len(summary.Jobs) != 0 {
		t.Fatal("invalid principal granted metadata")
	}
}

func TestMachineSummaryUsesMostSignificantStatePerKindAndNeverInventsSuccess(t *testing.T) {
	snapshot := state.Snapshot{Policies: []state.Policy{{ID: "p", SourceID: "alpha", TargetID: "t"}, {ID: "q", SourceID: "beta", TargetID: "t"}}}
	snapshot.Jobs = []state.Job{
		{ID: "b1", PolicyID: "p", State: "succeeded", Kind: "backup"},
		{ID: "b2", PolicyID: "p", State: "failed", Kind: "backup"},
		{ID: "a1", PolicyID: "p", State: "queued", Kind: "archive"},
		{ID: "a2", PolicyID: "p", State: "succeeded", Kind: "archive"},
		{ID: "c1", PolicyID: "p", State: "failed", Kind: "prune"},
		{ID: "x1", PolicyID: "q", State: "running", Kind: "backup"},
	}
	principal := access.Principal{ID: "admin", Role: access.Administrator}
	rows := visibleBrowserJobs(snapshot, principal)
	machines := summarizeMachines([]state.Source{{ID: "alpha", Kind: "linux"}, {ID: "beta", Kind: "qnap"}, {ID: "gamma", Kind: "windows"}}, rows, map[string]int64{"b1": 1700000000, "b2": 1800000000, "a2": 1900000000})
	if machines[0].LastBackup != 1700000000 {
		t.Fatalf("last backup must be the newest succeeded backup only: %+v", machines[0])
	}
	if len(machines) != 3 {
		t.Fatalf("machines: %+v", machines)
	}
	if got := machines[0]; got.Pips != [3]string{"failed", "queued", ""} || got.Overall != "failed" {
		t.Fatalf("alpha: %+v", got)
	}
	if got := machines[1]; got.Pips != [3]string{"running", "", ""} || got.Overall != "running" {
		t.Fatalf("beta: %+v", got)
	}
	if got := machines[2]; got.Pips != [3]string{"", "", ""} || got.Overall != "" {
		t.Fatalf("a source without jobs must stay unknown: %+v", got)
	}
}

func TestHistoryCountsOnlyTimedBackupsPerUTCDay(t *testing.T) {
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	today := time.Date(2026, 12, 5, 1, 0, 0, 0, time.UTC).Unix()
	old := time.Date(2026, 11, 1, 1, 0, 0, 0, time.UTC).Unix()
	rows := []browserRow{
		{ID: "a", Cells: []string{"a", "backup", "succeeded"}},
		{ID: "b", Cells: []string{"b", "backup", "failed"}},
		{ID: "c", Cells: []string{"c", "backup", "succeeded"}}, // no time: unknown, not counted
		{ID: "d", Cells: []string{"d", "archive", "succeeded"}},
		{ID: "e", Cells: []string{"e", "backup", "succeeded"}}, // older than the window
	}
	days, max := summarizeHistory(rows, map[string]int64{"a": today, "b": today, "d": today, "e": old}, now)
	last := days[historyDays-1]
	if len(days) != historyDays || last.OK != 1 || last.Failed != 1 || max != 2 || last.Label != "05.12." {
		t.Fatalf("history: %+v max=%d", last, max)
	}
	for _, d := range days[:historyDays-1] {
		if d.OK != 0 || d.Failed != 0 {
			t.Fatalf("unexpected counts: %+v", d)
		}
	}
}

func TestOverviewNoticeNamesOnlyWhatIsMissingOrStandsStill(t *testing.T) {
	b := &browserUI{}
	v := browserView{Language: "de", CanConnect: true}
	v.Summary = browserSummary{SourceCount: 1, TargetCount: 1, PlanCount: 1, AgentCount: 1, AgentsKnown: true}
	open := func() []browserSetupStep {
		v.Summary.Steps = b.setupSteps(v)
		return b.openPoints(v)
	}
	if got := open(); len(got) != 0 {
		t.Fatalf("notice without a gap: %+v", got)
	}
	v.Summary.PlanCount, v.Summary.AgentCount = 0, 0
	if got := open(); len(got) != 2 || got[0].Label != "Agenten" || got[0].Detail != "noch keine" || got[0].Href != "/admin/agents/connect" || got[1].Href != "/admin/plans" {
		t.Fatalf("missing setup: %+v", got)
	}
	v.Summary.PlanCount, v.Summary.AgentCount = 2, 1
	b.plans = &agentPlanOwner{phase: PlansActive, services: &planServices{records: []planRecord{{}}, blocked: []BlockedPlan{{ID: "p", Reason: PlanDamaged}}}}
	if got := open(); len(got) != 1 || got[0].Detail != "1 angehalten" {
		t.Fatalf("blocked plan: %+v", got)
	}
	v.CanConnect = false
	if got := open(); len(got) != 0 {
		t.Fatalf("plan state shown to other roles: %+v", got)
	}
}
