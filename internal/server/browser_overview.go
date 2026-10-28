package server

import (
	"context"
	"strings"
	"ur-backupos/internal/access"
	"ur-backupos/internal/state"
)

type browserSummary struct {
	Sources, Repositories, Queued, Active, Attention int
	Jobs                                             []browserRow
	Plans                                            []browserRow
	SourceCount, TargetCount, PlanCount              int
}

// All overview counts and rows use the SAME scope predicate as the job list.
func visibleBrowserJobs(snapshot state.Snapshot, principal access.Principal) []browserRow {
	rows := []browserRow{}
	for _, j := range snapshot.Jobs {
		for _, p := range snapshot.Policies {
			if p.ID != j.PolicyID {
				continue
			}
			repos := []string{p.TargetID}
			if j.ArchiveTargetID != "" {
				repos = append(repos, j.ArchiveTargetID)
			}
			if principal.Allows(access.ReadObject, access.Scope{SourceID: p.SourceID, RepositoryIDs: repos}) {
				rows = append(rows, browserRow{Cells: []string{j.ID, j.Kind, j.State, p.SourceID, strings.Join(repos, ", ")}, ID: j.ID})
			}
			break
		}
	}
	return rows
}
func (b *browserUI) overview(ctx context.Context, v *browserView) error {
	snapshot, err := b.store.Snapshot(ctx)
	if err != nil {
		return err
	}
	v.Summary = summarizeBrowserSnapshot(snapshot, v.Principal)
	inventory := visibleInventory(snapshot, v.Principal)
	schedules, err := b.store.Schedules(ctx)
	if err != nil {
		return err
	}
	v.Summary.SourceCount, v.Summary.TargetCount, v.Summary.PlanCount = len(inventory.Sources), len(inventory.Targets), len(inventory.Policies)
	v.Pools, err = b.store.JobPools(ctx)
	if err != nil {
		return err
	}
	plans := browserPlanRows(inventory, schedules, *v)
	v.Summary.Plans = plans[:min(4, len(plans))]
	return nil
}
func summarizeBrowserSnapshot(snapshot state.Snapshot, principal access.Principal) browserSummary {
	summary := browserSummary{}

	sources, repositories := map[string]bool{}, map[string]bool{}
	for _, policy := range snapshot.Policies {
		if principal.Allows(access.ReadObject, access.Scope{SourceID: policy.SourceID, RepositoryIDs: []string{policy.TargetID}}) {
			sources[policy.SourceID] = true
			repositories[policy.TargetID] = true
		}
	}
	summary.Sources, summary.Repositories = len(sources), len(repositories)
	rows := visibleBrowserJobs(snapshot, principal)
	for _, row := range rows {
		switch row.Cells[2] {
		case "queued":
			summary.Queued++
		case "running":
			summary.Active++
		case "failed", "reconciling":
			summary.Attention++
		}
	}
	summary.Jobs = rows[:min(5, len(rows))]
	return summary
}
