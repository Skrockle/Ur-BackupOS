package server

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/state"
	"ur-backupos/internal/storageprov"
)

// browserSetupStep is one line of the first-time setup list. Done is a
// reported fact (a confirmed rule, an observed ready pool, registered items),
// never a guess; Detail says what was found.
type browserSetupStep struct {
	Label, Detail, Href string
	Done, Next          bool // Next is the first one that is open
	Number              string
}

type browserSummary struct {
	Sources, Repositories, Queued, Active, Attention int
	SourceCount, TargetCount, PlanCount              int
	AgentCount                                       int
	AgentsKnown, HasBackup                           bool
	SetupOpen                                        bool
	Steps                                            []browserSetupStep // the first-time setup
	NextStart, PoolFree                              string             // empty: not known
	Days                                             []browserNight
	Machines                                         []browserMachineRow
	MoreMachines                                     bool
	Open                                             []browserOpenPoint
	Running                                          []browserNextRow
	Next                                             []browserNextRow
}

// browserNight is one column. Hide names the widths that leave it out.
type browserNight struct{ Label, Hide string }

type browserNightCell struct {
	State, Href, Text, Hide string
	Restored, Current       bool
}

type browserMachineRow struct {
	ID, State, Note string
	Cells           []browserNightCell
}

// browserOpenPoint is one thing that needs a person. State is failed or
// attention.
type browserOpenPoint struct{ State, Text, Detail, Href string }

type browserNextRow struct{ Name, Detail, At, Href string }

// All overview counts and rows use the SAME scope predicate as the job list.
func visibleBrowserJobs(snapshot state.Snapshot, principal access.Principal) []browserRow {
	rows := []browserRow{}
	for _, j := range visibleJobs(snapshot, principal) {
		rows = append(rows, browserRow{Cells: []string{j.ID, j.Kind, j.State, j.SourceID, strings.Join(j.Targets, ", ")}, ID: j.ID})
	}
	return rows
}

func (b *browserUI) overview(ctx context.Context, v *browserView, c state.VaultCaller) error {
	snapshot, err := b.store.Snapshot(ctx)
	if err != nil {
		return err
	}
	schedules, err := b.store.Schedules(ctx)
	if err != nil {
		return err
	}
	if v.Pools, err = b.store.JobPools(ctx); err != nil {
		return err
	}
	restored, err := b.store.RestoredPoints(ctx)
	if err != nil {
		return err
	}
	now := time.Now()
	v.Summary = summarizeBrowserSnapshot(snapshot, v.Principal)
	inventory := visibleInventory(snapshot, v.Principal)
	jobs := visibleJobs(snapshot, v.Principal)
	b.setupFacts(ctx, v, c, inventory, jobs)
	if v.Summary.AgentsKnown && v.Notice == "" {
		if n, err := b.store.AgentCredentialsExpiring(ctx, now); err == nil && n > 0 {
			v.Notice = "Der Ausweis eines Rechners läuft bald ab oder ist abgelaufen. Rechner einschalten."
		}
	}
	nights, machines := nightHistory(inventory.Sources, inventory.Policies, jobs, restored, scheduledPlans(schedules, v.Pools), now, v.Zone)
	v.Headline = machineHeadline(*v, machines)
	v.Summary.nightRows(*v, nights, machines)
	if point, ok := b.restoredPoint(*v); ok {
		v.Summary.Open = append(v.Summary.Open, point)
	}
	v.Summary.Open = append(v.Summary.Open, machinePoints(*v, machines)...)
	v.Summary.Open = append(v.Summary.Open, jobPoints(*v, jobs)...)
	v.Summary.Open = append(v.Summary.Open, b.poolHealthPoint(ctx, *v)...)
	v.Summary.Open = append(v.Summary.Open, b.storagePoint(ctx, *v, now)...)
	v.Summary.Open = append(v.Summary.Open, b.ledgerPoints(ctx, *v, now)...)
	v.Summary.Open = append(v.Summary.Open, b.diskPoints(*v, now)...)
	v.Summary.Open = append(v.Summary.Open, b.notifyPoint(*v)...)
	v.Summary.Open = append(v.Summary.Open, b.openPoints(*v)...)
	if point, ok := b.searchPoint(*v); ok {
		v.Summary.Open = append(v.Summary.Open, point)
	}
	if point, ok := b.certificatePoint(*v, now); ok {
		v.Summary.Open = append(v.Summary.Open, point)
	}
	if point, ok := b.configPoint(ctx, *v); ok {
		v.Summary.Open = append(v.Summary.Open, point)
	}
	if point, ok := b.configCopyPoint(*v, now); ok {
		v.Summary.Open = append(v.Summary.Open, point)
	}
	v.Summary.Steps = b.setupSteps(ctx, *v)
	v.Summary.SetupOpen = slices.ContainsFunc(v.Summary.Steps, func(s browserSetupStep) bool { return !s.Done })
	v.Summary.Running = runningRows(*v, jobs)
	v.Summary.Next = nextRows(*v, inventory.Policies, b.planRunFacts(ctx, c, snapshot.Jobs, schedules, v.Pools))
	if len(v.Summary.Next) > 0 {
		v.Summary.NextStart = v.Summary.Next[0].At
	}
	v.Summary.PoolFree = b.poolFree(ctx, *v, now)
	return nil
}

// scheduledPlans are the plans that start by themselves.
func scheduledPlans(schedules []state.Schedule, pools []state.JobPool) map[string]bool {
	out := map[string]bool{}
	for _, s := range schedules {
		out[s.PolicyID] = true
	}
	for _, p := range pools {
		for _, id := range p.PolicyIDs {
			out[id] = true
		}
	}
	return out
}

func machineHeadline(v browserView, machines []machineNights) string {
	if len(machines) == 0 {
		return v.Text("Noch kein Rechner registriert")
	}
	secured := 0
	for _, m := range machines {
		if m.Current == machineSecured || m.Current == machineRuns && m.Failed == 0 && m.LastOK > 0 {
			secured++
		}
	}
	return v.Number(secured) + " " + v.Text("von") + " " + v.Number(len(machines)) + " " + v.Text("Rechnern sind gesichert")
}

// nightLabel is the short date of a night, the evening it starts.
func (v browserView) nightLabel(day time.Time) string {
	if v.Language == "en" {
		return day.Format("02 Jan")
	}
	return day.Format("02.01.")
}

func (s *browserSummary) nightRows(v browserView, nights []time.Time, machines []machineNights) {
	hide := func(i int) string {
		switch age := len(nights) - i; {
		case age > 21:
			return "wide"
		case age > 10:
			return "medium"
		}
		return ""
	}
	for i, night := range nights {
		n := browserNight{Hide: hide(i)}
		if (len(nights)-1-i)%3 == 0 {
			n.Label = v.nightLabel(night)
		}
		s.Days = append(s.Days, n)
	}
	if len(machines) > maxNightMachines {
		s.MoreMachines = true
		machines = slices.Clone(machines)
		slices.SortStableFunc(machines, func(a, b machineNights) int { return machineRank(b.Current) - machineRank(a.Current) })
		machines = machines[:maxNightMachines]
	}
	for _, m := range machines {
		row := browserMachineRow{ID: m.ID, Note: m.note(v)}
		switch m.Current {
		case machineFailed:
			row.State = "failed"
		case machineUnclear, machineOverdue, machineNoBackup:
			row.State = "attention"
		}
		for i, night := range m.Nights {
			cell := browserNightCell{State: night.State, Restored: night.Restored, Hide: hide(i), Href: "/admin/sources/detail?id=" + m.ID}
			if night.State == "" {
				cell.Text = m.ID + ", " + v.nightLabel(nights[i]) + " " + v.Text("Keine Daten")
			} else {
				when := v.nightLabel(nights[i])
				if night.At > 0 {
					when = v.UnixDate(night.At)
				}
				cell.Href = "/admin/jobs/detail?id=" + night.JobID
				cell.Text = m.ID + ", " + when + ": " + v.nightStatus(night.State)
				if night.Cause != "" {
					cell.Text += ", " + v.Text(failureClassLabel(night.Cause))
				}
				if night.State == "succeeded" {
					cell.Text += ", " + v.backupStats(night.Stats).text(v)
				}
				if night.Restored {
					cell.Text += ", " + v.Text("daraus wiederhergestellt")
				}
			}
			row.Cells = append(row.Cells, cell)
		}
		s.Machines = append(s.Machines, row)
	}
}

func (v browserView) nightStatus(state string) string {
	if state == "succeeded" {
		return v.Text("Gesichert")
	}
	return v.Status(state)
}

// note is the short text at the end of the row.
func (m machineNights) note(v browserView) string {
	switch m.Current {
	case machineRuns:
		return v.Text("Läuft")
	case machineFailed:
		return v.Number(m.Failed) + "× " + v.Text("Fehler")
	case machineUnclear:
		return v.Text("Abgleich")
	case machineNoPlan:
		return v.Text("Ohne Plan")
	case machineNoBackup:
		return v.Text("Kein Backup")
	}
	if m.LastOK == 0 {
		return v.Text("Zeit unbekannt")
	}
	at := time.Unix(m.LastOK, 0).In(v.zone())
	if m.Current != machineSecured {
		return v.Text("seit") + " " + v.nightLabel(at)
	}
	return at.Format("15:04")
}

func machinePoints(v browserView, machines []machineNights) []browserOpenPoint {
	var out []browserOpenPoint
	for _, m := range machines {
		last := v.Text("Noch kein erfolgreiches Backup")
		if m.LastOK > 0 {
			last = v.Text("Letztes Backup") + " " + v.UnixDate(m.LastOK)
		}
		p := browserOpenPoint{State: "attention", Detail: last, Href: "/admin/jobs/detail?id=" + m.LastJob}
		switch m.Current {
		case machineFailed:
			p.State, p.Text = "failed", v.Number(m.Failed)+"× "+v.Text("fehlgeschlagen")
			if m.Cause != "" {
				p.Detail = v.Text(failureClassLabel(m.Cause)) + ". " + last
			}
		case machineUnclear:
			p.Text = v.Text("Abgleich erforderlich")
		case machineOverdue:
			at := time.Unix(m.LastOK, 0).In(v.zone())
			p.Text, p.Href = v.Text("kein Backup seit")+" "+v.nightLabel(at), "/admin/sources/detail?id="+m.ID
		case machineNoBackup:
			p.Text, p.Detail, p.Href = v.Text("noch kein Backup"), "", "/admin/sources/detail?id="+m.ID
		default:
			continue
		}
		p.Text = m.ID + ": " + p.Text
		out = append(out, p)
	}
	slices.SortStableFunc(out, func(a, b browserOpenPoint) int { return strings.Compare(b.State, a.State) })
	return out
}

func jobKindLabel(kind string) string {
	switch kind {
	case "backup":
		return "Backup"
	case "archive":
		return "Kopie"
	case "restore":
		return "Restore"
	case "prune":
		return "Wartung"
	case "catalog":
		return "Dateikatalog"
	}
	return kind
}

// jobPoints are the other kinds of work: open is what needs reconciliation and
// a kind whose last job for a plan failed.
func jobPoints(v browserView, jobs []visibleJob) []browserOpenPoint {
	last := map[string]visibleJob{}
	var open []visibleJob
	for _, j := range jobs {
		switch {
		case j.Kind == "backup":
		case j.State == "reconciling":
			open = append(open, j)
		case j.State == "failed" || j.State == "succeeded":
			key := j.PolicyID + "/" + j.Kind
			if old, ok := last[key]; !ok || j.FinishedAt >= old.FinishedAt {
				last[key] = j
			}
		}
	}
	for _, j := range last {
		if j.State == "failed" && !j.Abandoned {
			open = append(open, j)
		}
	}
	slices.SortFunc(open, func(a, b visibleJob) int { return strings.Compare(a.ID, b.ID) })
	var out []browserOpenPoint
	for _, j := range open {
		p := browserOpenPoint{State: "attention", Text: j.SourceID + ": " + v.Text(jobKindLabel(j.Kind)) + ", " + v.Status(j.State), Href: "/admin/jobs/detail?id=" + j.ID}
		if j.State == "failed" {
			p.State, p.Detail = "failed", v.UnixDate(j.FinishedAt)
		}
		if j.FailureClass != "" {
			p.Detail = v.Text(failureClassLabel(j.FailureClass))
		}
		out = append(out, p)
	}
	return out[:min(8, len(out))]
}

func runningRows(v browserView, jobs []visibleJob) []browserNextRow {
	var out []browserNextRow
	for _, j := range jobs {
		if j.State == "running" && len(out) < 8 {
			out = append(out, browserNextRow{Name: j.SourceID, Detail: v.Text(jobKindLabel(j.Kind)), At: v.Text("Läuft"), Href: "/admin/jobs/detail?id=" + j.ID})
		}
	}
	return out
}

// nextRows lists the next starts. A plan that cannot run has none.
func nextRows(v browserView, policies []state.Policy, facts planRunFacts) []browserNextRow {
	type start struct {
		at time.Time
		p  state.Policy
	}
	var starts []start
	for _, p := range policies {
		run := planRun(p, facts)
		if run.State == PlanRuns {
			run.Next = nextRun(p.ID, facts)
		}
		if !run.Next.IsZero() {
			starts = append(starts, start{run.Next, p})
		}
	}
	slices.SortFunc(starts, func(a, b start) int { return cmp.Or(a.at.Compare(b.at), strings.Compare(a.p.ID, b.p.ID)) })
	var out []browserNextRow
	for _, s := range starts[:min(5, len(starts))] {
		out = append(out, browserNextRow{Name: s.p.SourceID, Detail: v.Text("Backupplan") + " " + s.p.ID, At: v.shortDate(s.at), Href: "/admin/plans/detail?id=" + s.p.ID})
	}
	return out
}

func (v browserView) zone() *time.Location {
	if v.Zone == nil {
		return time.UTC
	}
	return v.Zone
}

// shortDate leaves out seconds and zone; the footer names the zone.
func (v browserView) shortDate(at time.Time) string {
	at = at.In(v.zone())
	return v.nightLabel(at) + " " + at.Format("15:04")
}

// poolFree is the free capacity of a fresh observation, empty when unknown.
func (b *browserUI) poolFree(ctx context.Context, v browserView, now time.Time) string {
	if !v.CanStorage {
		return ""
	}
	free, ok := b.freeSpace(ctx, now)
	if !ok {
		return ""
	}
	return v.size(free)
}

// freeSpace is what the pool can still take, from a current observation only.
func (b *browserUI) freeSpace(ctx context.Context, now time.Time) (float64, bool) {
	obs, err := b.storage(ctx)
	if err != nil || now.Sub(obs.ObservedAt) > storageObservationLifetime {
		return 0, false
	}
	free, _, ok := obs.capacity()
	return free, ok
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
	for _, j := range visibleJobs(snapshot, principal) {
		switch j.State {
		case "queued":
			summary.Queued++
		case "running":
			summary.Active++
		case "failed", "reconciling":
			summary.Attention++
		}
	}
	return summary
}

// setupFacts counts what setupSteps reports on.
func (b *browserUI) setupFacts(ctx context.Context, v *browserView, c state.VaultCaller, inventory state.Snapshot, jobs []visibleJob) {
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
	v.Summary.HasBackup = slices.ContainsFunc(jobs, func(j visibleJob) bool { return j.Kind == "backup" && j.State == "succeeded" })
}

// nextStep leads on from a finished step of the first-time setup. Nothing is
// left once everything is set up, or when the state cannot be read.
func (b *browserUI) nextStep(ctx context.Context, v browserView, c state.VaultCaller) *browserSetupStep {
	snapshot, err := b.store.Snapshot(ctx)
	if err != nil {
		return nil
	}
	b.setupFacts(ctx, &v, c, visibleInventory(snapshot, v.Principal), visibleJobs(snapshot, v.Principal))
	for _, step := range b.setupSteps(ctx, v) {
		if step.Next {
			return &step
		}
	}
	return nil
}

// setupSteps lists the first-time setup in order. Steps that this system
// cannot report on (no firewall helper, no storage observation) are left out
// rather than shown as open.
func (b *browserUI) setupSteps(ctx context.Context, v browserView) []browserSetupStep {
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
		st, known := b.firewall.readStatus()
		detail, done := firewallState(v, st, known), known && st.State != "failed"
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
	} else if b.poolSpool != nil && b.poolHealth != nil && v.CanStorage {
		done, detail := false, v.Text("noch nicht eingerichtet")
		if b.poolInSetup() {
			detail = v.Text("Pool wird angelegt")
		} else if b.poolHealth.health(ctx).State != storageprov.PoolUnknown {
			done, detail = true, v.Text("Pool eingerichtet")
		} else if _, asked := b.poolSpool.readStatus(); asked {
			detail = v.Text("Unbekannt")
		}
		add("Speicher", detail, "/admin/storage/pool", done)
	}
	if v.Summary.AgentsKnown {
		add("Rechner anbinden", count(v.Summary.AgentCount, v.Text("verbunden")), connectPath, v.Summary.AgentCount > 0)
	} else {
		add("Rechner", count(v.Summary.SourceCount, v.Text("registriert")), "/admin/sources", v.Summary.SourceCount > 0)
	}
	detail := v.Text("noch keine")
	if v.Summary.HasBackup {
		detail = v.Text("Abgeschlossen")
	}
	add("Erstes Backup", detail, "/admin/plans", v.Summary.HasBackup)
	for i := range steps {
		if !steps[i].Done {
			steps[i].Next = true
			break
		}
	}
	return steps
}

// storagePoint says that the storage is filling up, at the same marks as the
// notification. Unknown is no alarm.
func (b *browserUI) storagePoint(ctx context.Context, v browserView, now time.Time) []browserOpenPoint {
	if !v.CanStorage {
		return nil
	}
	used, ok := b.storageUsed(ctx, now)
	if !ok || used < 80 {
		return nil
	}
	state := "attention"
	if used >= 95 {
		state = "failed"
	}
	return []browserOpenPoint{{state, v.Text("Speicher") + ": " + v.Number(used) + " % " + v.Text("belegt"), "", "/admin/storage"}}
}

// openPoints is what else stands still: the clock and plans the server refuses
// to run. Open setup steps have their own list.
func (b *browserUI) openPoints(v browserView) []browserOpenPoint {
	var open []browserOpenPoint
	if b.hostSetup != nil && v.CanManage {
		if clock, ok := b.hostSetup.clock(); ok && !clock.Synchronized {
			open = append(open, browserOpenPoint{"attention", v.Text("Uhr") + ": " + v.Text("Nicht synchron"), "", "/admin/system/host"})
		}
	}
	if b.hostSetup != nil && v.CanManage {
		if st, ok := b.hostSetup.readStatus(); ok && st.State == "default" && st.Setup.Zone == "UTC" {
			open = append(open, browserOpenPoint{"attention", v.Text("Zeitzone nicht eingestellt"), "UTC", "/admin/system/host"})
		}
	}
	if b.plans == nil || !v.CanConnect {
		return open
	}
	plans := plansView(v, b.plans.status())
	if plans == nil {
		return open
	}
	for _, row := range plans.Rows {
		if row.State == "failed" {
			open = append(open, browserOpenPoint{"failed", v.Text("Backupplan") + " " + row.ID + ": " + v.Text("angehalten"), row.Text, connectPath})
		}
	}
	return open
}
