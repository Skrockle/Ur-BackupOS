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
	Machines                                         []browserMachine
}

// browserMachine summarizes the visible job states of one source by kind. Each
// pip is the most significant state among the visible jobs of that kind
// (failed/reconciling > running > queued > succeeded); an empty state means no
// visible job of that kind exists. LastBackup is the newest backend-confirmed
// finish time (UTC unix seconds) of a succeeded backup job; zero means unknown
// (no such job, or it finished before the store recorded times).
type browserMachine struct {
	ID, Kind   string
	Pips       [3]string // backup, archive (copy), restore
	Overall    string
	LastBackup int64
}

var browserPipKinds = [3]string{"backup", "archive", "restore"}

func jobStateRank(state string) int {
	switch state {
	case "failed", "reconciling":
		return 4
	case "running":
		return 3
	case "queued":
		return 2
	case "succeeded":
		return 1
	}
	return 0
}

func summarizeMachines(sources []state.Source, rows []browserRow, finished map[string]int64) []browserMachine {
	machines := make([]browserMachine, 0, len(sources))
	for _, source := range sources {
		m := browserMachine{ID: source.ID, Kind: source.Kind}
		for _, row := range rows {
			if row.Cells[3] != source.ID {
				continue
			}
			if row.Cells[1] == "backup" && row.Cells[2] == "succeeded" && finished[row.ID] > m.LastBackup {
				m.LastBackup = finished[row.ID]
			}
			for i, kind := range browserPipKinds {
				if row.Cells[1] == kind && jobStateRank(row.Cells[2]) > jobStateRank(m.Pips[i]) {
					m.Pips[i] = row.Cells[2]
				}
			}
		}
		for _, pip := range m.Pips {
			if jobStateRank(pip) > jobStateRank(m.Overall) {
				m.Overall = pip
			}
		}
		machines = append(machines, m)
	}
	return machines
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
	finished := map[string]int64{}
	for _, j := range snapshot.Jobs {
		finished[j.ID] = j.FinishedAt
	}
	v.Summary.Machines = summarizeMachines(inventory.Sources, visibleBrowserJobs(snapshot, v.Principal), finished)
	v.Summary.Machines = v.Summary.Machines[:min(10, len(v.Summary.Machines))]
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
