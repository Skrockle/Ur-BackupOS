package server

import (
	"slices"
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
	if summary.Active != 1 || summary.Queued != 2 || summary.Attention != 2 || summary.Sources != 1 || summary.Repositories != 1 {
		t.Fatalf("scope leak or incorrect counts: %+v", summary)
	}
	for _, row := range visibleBrowserJobs(snapshot, principal) {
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
	if summary.Active != 0 || summary.Sources != 0 || len(visibleBrowserJobs(snapshot, principal)) != 0 {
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

func TestNightsShowTheLastOutcomeOfEveryPlanAndLeaveGapsUnknown(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 27, 8, 40, 0, 0, berlin)
	at := func(day, hour int) int64 { return time.Date(2026, 12, day, hour, 5, 0, 0, berlin).Unix() }
	job := func(id, policy, status string, end int64) state.Job {
		return state.Job{ID: id, PolicyID: policy, Kind: "backup", State: status, FinishedAt: end}
	}
	snapshot := state.Snapshot{
		Sources:  []state.Source{{ID: "a"}, {ID: "b"}, {ID: "c"}, {ID: "d"}, {ID: "e"}, {ID: "f"}},
		Policies: []state.Policy{{ID: "a1", SourceID: "a", TargetID: "t"}, {ID: "a2", SourceID: "a", TargetID: "t"}, {ID: "b1", SourceID: "b", TargetID: "t"}, {ID: "c1", SourceID: "c", TargetID: "t"}, {ID: "d1", SourceID: "d", TargetID: "t"}, {ID: "f1", SourceID: "f", TargetID: "t"}},
		Jobs: []state.Job{
			job("a-good", "a1", "succeeded", at(27, 2)), job("a-bad", "a2", "failed", at(26, 23)), // same night, two plans
			job("a-older", "a2", "failed", at(25, 23)),
			job("b-bad", "b1", "failed", at(26, 22)), job("b-retry", "b1", "succeeded", at(27, 3)), // the retry counts
			job("b-untimed", "b1", "succeeded", 0), // no time: no night
			job("c-old", "c1", "succeeded", at(24, 2)),
			job("f-run", "f1", "running", 0), job("f-good", "f1", "succeeded", at(26, 2)),
			{ID: "copy", PolicyID: "c1", Kind: "archive", State: "succeeded", FinishedAt: at(27, 2)}, // not a backup
		},
	}
	jobs := visibleJobs(snapshot, access.Principal{ID: "admin", Role: access.Administrator})
	history := func(scheduled map[string]bool) ([]time.Time, map[string]machineNights) {
		nights, all := nightHistory(snapshot.Sources, snapshot.Policies, jobs, map[string]bool{"b-retry": true}, scheduled, now, berlin)
		out := map[string]machineNights{}
		for _, m := range all {
			out[m.ID] = m
		}
		return nights, out
	}
	nights, m := history(map[string]bool{"c1": true})
	const last = nightCount - 1
	if len(nights) != nightCount || nights[last].Format("2006-01-02") != "2026-12-26" || nights[0].Format("2006-01-02") != "2026-11-27" {
		t.Fatal(nights)
	}
	for id, want := range map[string]machineState{"a": machineFailed, "b": machineSecured, "c": machineOverdue, "d": machineNoBackup, "e": machineNoPlan, "f": machineRuns} {
		if m[id].Current != want {
			t.Fatalf("%s: %+v", id, m[id])
		}
	}
	if n := m["a"].Nights; n[last].JobID != "a-bad" || n[last-1].JobID != "a-older" || n[last-2].State != "" || m["a"].Failed != 2 {
		t.Fatalf("worst plan: %+v", m["a"])
	}
	if n := m["b"].Nights; n[last].JobID != "b-retry" || !n[last].Restored {
		t.Fatalf("retry: %+v", n[last])
	}
	if n := m["c"].Nights; n[last-3].JobID != "c-old" || n[last].State != "" {
		t.Fatalf("a night without a job must stay unknown: %+v", n)
	}
	if n := m["f"].Nights; n[last].State != "running" || n[last-1].State != "succeeded" {
		t.Fatalf("running: %+v", n)
	}
	if _, m = history(nil); m["c"].Current != machineOld {
		t.Fatal("a plan without a schedule has no due date")
	}
	v := browserView{Language: "de", Zone: berlin}
	nights, all := nightHistory(snapshot.Sources, snapshot.Policies, jobs, nil, map[string]bool{"c1": true}, now, berlin)
	if got := machineHeadline(v, all); got != "2 von 6 Rechnern sind gesichert" {
		t.Fatal(got)
	}
	v.Summary.nightRows(v, nights, all)
	cell := v.Summary.Machines[2].Cells[last]
	if cell.Text != "c, 26.12. Keine Daten" || cell.Href != "/admin/sources/detail?id=c" {
		t.Fatalf("%+v", cell)
	}
	if points := machinePoints(v, all); len(points) != 3 || points[0].Text != "a: 2× fehlgeschlagen" || points[1].Text != "c: kein Backup seit 24.12." || points[2].Text != "d: noch kein Backup" {
		t.Fatalf("%+v", points)
	}
}

func TestMorningAfterANightWithoutBackupShowsTheGap(t *testing.T) {
	nights, _ := nightHistory(nil, nil, nil, nil, nil, time.Date(2026, 12, 27, 8, 0, 0, 0, time.UTC), nil)
	if got := nights[nightCount-1].Format("2006-01-02"); got != "2026-12-26" {
		t.Fatal(got)
	}
}

func TestNightAtNoonWaitsForItsFirstJob(t *testing.T) {
	now := time.Date(2026, 12, 27, 13, 0, 0, 0, time.UTC)
	policies := []state.Policy{{ID: "p", SourceID: "a"}}
	jobs := []visibleJob{{Job: state.Job{ID: "j", PolicyID: "p", Kind: "backup", State: "succeeded", FinishedAt: now.Add(-11 * time.Hour).Unix()}}}
	for _, running := range []bool{false, true} {
		want := "2026-12-26"
		if running {
			want = "2026-12-27"
			jobs = append(jobs, visibleJob{Job: state.Job{ID: "k", PolicyID: "p", Kind: "backup", State: "running"}})
		}
		nights, _ := nightHistory([]state.Source{{ID: "a"}}, policies, jobs, nil, nil, now, nil)
		if got := nights[nightCount-1].Format("2006-01-02"); got != want {
			t.Fatal(running, got)
		}
	}
}

func TestOverviewNamesOnlyWhatIsMissingOrStandsStill(t *testing.T) {
	b := &browserUI{}
	v := browserView{Language: "de", CanConnect: true}
	v.Summary = browserSummary{SourceCount: 1, TargetCount: 1, PlanCount: 1, AgentCount: 1, AgentsKnown: true}
	missing := func() []browserSetupStep {
		return slices.DeleteFunc(b.setupSteps(v), func(s browserSetupStep) bool { return s.Done })
	}
	if got := missing(); len(got) != 0 || len(b.openPoints(v)) != 0 {
		t.Fatalf("notice without a gap: %+v", got)
	}
	v.Summary.PlanCount, v.Summary.AgentCount = 0, 0
	if got := missing(); len(got) != 2 || got[0].Label != "Agenten" || got[0].Detail != "noch keine" || got[0].Href != "/admin/agents/connect" || got[1].Href != "/admin/plans" {
		t.Fatalf("missing setup: %+v", got)
	}
	b.plans = &agentPlanOwner{phase: PlansActive, services: &planServices{records: []planRecord{{}}, blocked: []BlockedPlan{{ID: "p", Reason: PlanDamaged}}}}
	if got := b.openPoints(v); len(got) != 1 || got[0].Text != "Backupplan p: angehalten" || got[0].Detail != "Plandaten beschädigt" {
		t.Fatalf("blocked plan: %+v", got)
	}
	v.CanConnect = false
	if got := b.openPoints(v); len(got) != 0 {
		t.Fatalf("plan state shown to other roles: %+v", got)
	}
}

func TestJobPointsForgetAFailureOnceTheSameWorkSucceeds(t *testing.T) {
	v := browserView{Language: "de"}
	job := func(id, kind, status string, end int64) visibleJob {
		return visibleJob{Job: state.Job{ID: id, PolicyID: "p", Kind: kind, State: status, FinishedAt: end}, SourceID: "a"}
	}
	jobs := []visibleJob{job("r1", "restore", "failed", 100), job("r2", "restore", "succeeded", 200), job("c1", "archive", "failed", 300), job("m1", "prune", "reconciling", 0), job("b1", "backup", "failed", 300)}
	got := jobPoints(v, jobs)
	if len(got) != 2 || got[0].Text != "a: Kopie, Fehlgeschlagen" || got[1].Text != "a: Wartung, Abgleich erforderlich" {
		t.Fatalf("%+v", got)
	}
}
