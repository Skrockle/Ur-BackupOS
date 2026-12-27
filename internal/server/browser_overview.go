package server

import (
	"context"
	"strings"
	"time"
	"ur-backupos/internal/access"
	"ur-backupos/internal/state"
)

// browserSetupStep is one line of the first-time setup list. Done is a
// reported fact (a confirmed rule, an observed ready pool, registered items),
// never a guess; Detail says what was found.
type browserSetupStep struct {
	Label, Detail, Href string
	Done                bool
	Number              string
}

type browserSummary struct {
	Sources, Repositories, Queued, Active, Attention int
	Jobs                                             []browserRow
	Plans                                            []browserRow
	SourceCount, TargetCount, PlanCount              int
	AgentCount                                       int
	AgentsKnown                                      bool
	Steps                                            []browserSetupStep
	Open                                             []browserSetupStep // what is missing or stands still
	Machines                                         []browserMachine
	History                                          []browserDay
	HistoryMax                                       int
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
func (b *browserUI) overview(ctx context.Context, v *browserView, c state.VaultCaller) error {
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
	visible := visibleBrowserJobs(snapshot, v.Principal)
	v.Summary.Machines = summarizeMachines(inventory.Sources, visible, finished)
	v.Summary.History, v.Summary.HistoryMax = summarizeHistory(visible, finished, time.Now())
	v.Summary.Machines = v.Summary.Machines[:min(10, len(v.Summary.Machines))]
	v.Summary.SourceCount, v.Summary.TargetCount, v.Summary.PlanCount = len(inventory.Sources), len(inventory.Targets), len(inventory.Policies)
	if b.agentConnectable(*v) {
		if ids, err := b.store.ListIdentities(ctx, c); err == nil {
			v.Summary.AgentsKnown = true
			for _, m := range ids {
				if m.Role == access.Agent && m.State == "active" {
					v.Summary.AgentCount++
				}
			}
		}
	}
	if v.Summary.AgentsKnown && v.Notice == "" {
		if n, err := b.store.AgentCredentialsExpiring(ctx, time.Now(), 2*time.Hour); err == nil && n > 0 {
			v.Notice = "Mindestens ein Agentenzertifikat läuft in weniger als zwei Stunden ab oder ist abgelaufen. Automatische Erneuerung prüfen."
		}
	}
	v.Summary.Steps = b.setupSteps(*v)
	v.Summary.Open = b.openPoints(*v)
	v.Pools, err = b.store.JobPools(ctx)
	if err != nil {
		return err
	}
	plans := browserPlanRows(inventory, schedules, *v, b.planRunFacts(ctx, c, snapshot.Jobs, schedules, v.Pools))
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

// historyDays is the length of the overview history in UTC days.
const historyDays = 14

// browserDay counts backend-confirmed backup endings of one UTC day. The bar
// geometry is precomputed because the CSP forbids inline styles.
type browserDay struct {
	Label            string
	OK, Failed       int
	OKY, OKH, FY, FH int
	X                int
}

// summarizeHistory counts visible backup jobs by the UTC day they finished.
// Jobs without a recorded time are not counted: unknown stays unknown.
func summarizeHistory(rows []browserRow, finished map[string]int64, now time.Time) ([]browserDay, int) {
	now = now.UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	days := make([]browserDay, historyDays)
	for i := range days {
		days[i].Label = today.AddDate(0, 0, i-historyDays+1).Format("02.01.")
		days[i].X = i*20 + 4
	}
	first := today.AddDate(0, 0, 1-historyDays).Unix()
	for _, row := range rows {
		at := finished[row.ID]
		if row.Cells[1] != "backup" || at < first || at >= today.AddDate(0, 0, 1).Unix() {
			continue
		}
		i := int((at - first) / 86400)
		switch row.Cells[2] {
		case "succeeded":
			days[i].OK++
		case "failed":
			days[i].Failed++
		}
	}
	max := 0
	for _, d := range days {
		max = maxInt(max, d.OK+d.Failed)
	}
	const height = 60
	for i := range days {
		if max == 0 {
			break
		}
		days[i].OKH = days[i].OK * height / max
		days[i].FH = days[i].Failed * height / max
		if days[i].OK > 0 && days[i].OKH == 0 {
			days[i].OKH = 1
		}
		if days[i].Failed > 0 && days[i].FH == 0 {
			days[i].FH = 1
		}
		days[i].FY = height - days[i].FH
		days[i].OKY = days[i].FY - days[i].OKH
	}
	return days, max
}

func maxInt(a, b int) int {
	if b > a {
		return b
	}
	return a
}

// setupSteps lists the first-time setup in order. Steps that this system
// cannot report on (no firewall helper, no storage observation) are left out
// rather than shown as open.
func (b *browserUI) setupSteps(v browserView) []browserSetupStep {
	var steps []browserSetupStep
	add := func(label, detail, href string, done bool) {
		steps = append(steps, browserSetupStep{Label: v.Text(label), Detail: detail, Href: href, Done: done, Number: v.Number(len(steps) + 1)})
	}
	count := func(n int, what string) string {
		if n == 0 {
			return v.Text("noch keine")
		}
		return v.Number(n) + " " + what
	}
	if b.firewall != nil && v.CanManage {
		done, detail := false, v.Text("Nicht eingerichtet")
		if st, ok := b.firewall.readStatus(); ok {
			switch st.effective(time.Now()) {
			case "expired":
				detail = v.Text("Test abgelaufen")
			case "confirmed":
				done, detail = true, v.Text("Dauerhaft aktiv")
			case "trial":
				detail = v.Text("Test läuft")
			default:
				detail = v.Text("Fehlgeschlagen")
			}
		}
		add("Zugang", detail, "/admin/setup/firewall", done)
	}
	if b.storageObservationFile != "" && v.CanStorage {
		done, detail := false, v.Text("Unbekannt")
		if obs, err := readStorageObservation(b.storageObservationFile); err == nil {
			detail = v.Text("Nicht bereit")
			if obs.Pool != nil && obs.Pool.Ready != nil && *obs.Pool.Ready {
				done, detail = true, v.Text("Bereit")
			}
		}
		add("Speicher", detail, "/admin/storage", done)
	}
	add("Quellen", count(v.Summary.SourceCount, v.Text("registriert")), "/admin/sources", v.Summary.SourceCount > 0)
	add("Sicherungsziele", count(v.Summary.TargetCount, v.Text("registriert")), "/admin/targets", v.Summary.TargetCount > 0)
	if v.Summary.AgentsKnown {
		add("Agenten", count(v.Summary.AgentCount, v.Text("verbunden")), "/admin/agents/connect", v.Summary.AgentCount > 0)
	}
	add("Backuppläne", count(v.Summary.PlanCount, v.Text("angelegt")), "/admin/plans", v.Summary.PlanCount > 0)
	return steps
}

// openPoints is the notice of the overview: setup steps that are not done and
// plans the server refuses to run. Without either there is no notice.
func (b *browserUI) openPoints(v browserView) []browserSetupStep {
	var open []browserSetupStep
	for _, step := range v.Summary.Steps {
		if !step.Done {
			open = append(open, step)
		}
	}
	if b.plans == nil || !v.CanConnect {
		return open
	}
	plans := plansView(v, b.plans.status())
	if plans == nil {
		return open
	}
	still := 0
	for _, row := range plans.Rows {
		if row.State == "failed" {
			still++
		}
	}
	if still > 0 {
		open = append(open, browserSetupStep{Label: v.Text("Backuppläne"), Detail: v.Number(still) + " " + v.Text("angehalten"), Href: "/admin/agents/connect"})
	}
	return open
}
