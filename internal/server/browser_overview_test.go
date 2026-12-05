package server

import (
	"testing"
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
