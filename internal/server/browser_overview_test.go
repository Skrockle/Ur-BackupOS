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
