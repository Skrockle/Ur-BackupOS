package server

import (
	"cmp"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"ur-backupos/internal/identifiers"
	"ur-backupos/internal/state"
)

// browserMachinesView is the list of computers: every registered source with
// its state, last backup and next run.
type browserMachinesView struct {
	Filters          []browserLink
	Columns          []browserSortColumn
	Rows             []browserMachineItem
	ShowSize, Search bool
}

type browserLink struct {
	Label, Href string
	Count       string
	Current     bool
}

type browserSortColumn struct {
	Label, Href, Sort string // Sort is the aria-sort value of the active column
	Number            bool
}

type browserMachineItem struct {
	ID, Kind, State, StateText, Last, Next, Size, Connection string
	Strip                                                    []browserNightCell
	Stats                                                    browserBackupStats
	HasBackup                                                bool
	backupBytes                                              int64
	attention, restored                                      bool
	lastAt                                                   int64
	nextAt                                                   time.Time
	bytes                                                    uint64
	sized                                                    bool
}

// browserMachineView is one computer: its nights, the selected job, its setup
// and the list of restore points or of all jobs.
type browserMachineView struct {
	ID, Points, Last, Next, Size string
	Days                         []browserNight
	Nights                       []browserNightCell
	Job                          *browserMachineJob
	Facts                        []browserFact
	Plans                        []browserMachinePlan
	Tabs                         []browserLink
	History                      bool
	Rows                         []browserMachineJob
}

type browserMachineJob struct {
	ID, At, Kind, State, StateText, Plan, Target, Cause string
	Select, RestoreHref                                 string
	Restored                                            bool
	Stats                                               *browserBackupStats
}

type browserMachinePlan struct {
	ID, Detail, Target string
	Run                bool
}

const (
	machinePageRows = 25
	stripNights     = 14
)

func machineStateText(s machineState) (string, string) {
	switch s {
	case machineSecured:
		return "succeeded", "Gesichert"
	case machineRuns:
		return "running", "Läuft"
	case machineFailed:
		return "failed", "Fehlgeschlagen"
	case machineUnclear:
		return "reconciling", "Abgleich erforderlich"
	case machineOverdue:
		return "reconciling", "Überfällig"
	case machineNoBackup:
		return "reconciling", "Kein Backup"
	case machineOld:
		return "", "Veraltet"
	}
	return "", "Ohne Plan"
}

// needsAttention matches the open points of the overview.
func (s machineState) needsAttention() bool {
	return s == machineFailed || s == machineUnclear || s == machineOverdue || s == machineNoBackup
}

// machineData is what both pages read, limited to what the caller may see.
type machineData struct {
	inventory state.Snapshot
	policies  []state.Policy // all of them: only to see whether a target is shared
	jobs      []visibleJob
	restored  map[string]bool
	facts     planRunFacts
	nights    []time.Time
	machines  []machineNights
}

func (b *browserUI) machineData(r *http.Request, c state.VaultCaller) (machineData, error) {
	var d machineData
	snapshot, err := b.store.Snapshot(r.Context())
	if err != nil {
		return d, err
	}
	schedules, err := b.store.Schedules(r.Context())
	if err != nil {
		return d, err
	}
	pools, err := b.store.JobPools(r.Context())
	if err != nil {
		return d, err
	}
	if d.restored, err = b.store.RestoredPoints(r.Context()); err != nil {
		return d, err
	}
	d.inventory, d.policies = visibleInventory(snapshot, c.Principal), snapshot.Policies
	d.jobs = visibleJobs(snapshot, c.Principal)
	d.facts = b.planRunFacts(r.Context(), c, snapshot.Jobs, schedules, pools)
	d.nights, d.machines = nightHistory(d.inventory.Sources, d.inventory.Policies, d.jobs, d.restored, scheduledPlans(schedules, pools), time.Now(), b.zone())
	return d, nil
}

// next is the earliest start of the plans of a computer. Without one, text
// says why.
func (d machineData) next(v browserView, source string) (time.Time, string) {
	var at time.Time
	text := ""
	for _, p := range d.inventory.Policies {
		if p.SourceID != source {
			continue
		}
		run := planRun(p, d.facts)
		if run.State == PlanRuns {
			run.Next = nextRun(p.ID, d.facts)
		}
		if !run.Next.IsZero() && (at.IsZero() || run.Next.Before(at)) {
			at = run.Next
		}
		if text == "" {
			text = planRunText(v, run)
		}
	}
	if !at.IsZero() {
		return at, v.shortDate(at)
	}
	return at, cmp.Or(text, v.Text("Ohne Plan"))
}

// size is what the buckets of a computer hold. It is known only when no other
// computer writes into them.
func (d machineData) size(b *browserUI, source string, observed map[string]storageBucket) (uint64, bool) {
	targets, buckets := map[string]bool{}, map[string]bool{}
	for _, p := range d.inventory.Policies {
		if p.SourceID == source && slices.ContainsFunc(d.inventory.Targets, func(t state.Target) bool { return t.ID == p.TargetID }) {
			targets[p.TargetID] = true
			for _, bucket := range b.targetBuckets[p.TargetID] {
				buckets[bucket] = true
			}
		}
	}
	for _, p := range d.policies {
		if p.SourceID == source && !targets[p.TargetID] {
			return 0, false // a target the viewer may not see
		}
		if p.SourceID != source && (targets[p.TargetID] || slices.ContainsFunc(b.targetBuckets[p.TargetID], func(name string) bool { return buckets[name] })) {
			return 0, false
		}
	}
	for target := range targets {
		if len(b.targetBuckets[target]) == 0 {
			return 0, false
		}
	}
	var sum uint64
	for bucket := range buckets {
		seen, ok := observed[bucket]
		if !ok || seen.SizeBytes == nil {
			return 0, false
		}
		sum += *seen.SizeBytes
	}
	return sum, len(buckets) > 0
}

// machineRoute serves the list and the page of a computer.
func (b *browserUI) machineRoute(w http.ResponseWriter, r *http.Request, c state.VaultCaller, v *browserView, fail func(int, string)) bool {
	detail := r.URL.Path == "/admin/sources/detail"
	if !detail && r.URL.Path != "/admin/sources" {
		return false
	}
	if r.Method != http.MethodGet {
		fail(405, "Für diese Ansicht sind keine Änderungen verfügbar.")
		return true
	}
	allowed := []string{"q", "page", "filter", "sort"}
	if detail {
		allowed = []string{"id", "job", "view", "page"}
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	valid := err == nil
	for k, values := range query {
		valid = valid && contains(allowed, k) && len(values) == 1
	}
	if !valid {
		fail(400, "Ungültige Listenparameter.")
		return true
	}
	if raw := query.Get("page"); raw != "" {
		if v.Page, err = strconv.Atoi(raw); err != nil || v.Page < 1 || v.Page > 1000 {
			fail(400, "Ungültige Seite.")
			return true
		}
	}
	id := query.Get("id")
	if detail && (!identifiers.Valid(id) || query.Has("job") && !identifiers.Valid(query.Get("job")) || !contains([]string{"", "jobs"}, query.Get("view"))) {
		fail(400, "Eine gültige öffentliche Kennung ist erforderlich.")
		return true
	}
	data, err := b.machineData(r, c)
	if err != nil {
		fail(503, "Zustand konnte nicht geladen werden. Seite erneut öffnen.")
		return true
	}
	v.Section, v.ListPath = "sources", "/admin/sources"
	if !detail {
		b.machineList(w, r, c, v, data, query, fail)
		return true
	}
	at := slices.IndexFunc(data.machines, func(m machineNights) bool { return m.ID == id })
	if at < 0 {
		fail(404, "Objekt nicht gefunden oder nicht für Ihren Bereich freigegeben.")
		return true
	}
	if !b.machineDetail(r, c, v, data, data.machines[at], query) {
		fail(404, "Objekt nicht gefunden oder nicht für Ihren Bereich freigegeben.")
		return true
	}
	b.render(w, 200, *v)
	return true
}

type machineFilter struct {
	key, label string
	match      func(browserMachineItem) bool
}

var machineFilters = []machineFilter{
	{"", "Alle Rechner", func(browserMachineItem) bool { return true }},
	{"attention", "Handlungsbedarf", func(m browserMachineItem) bool { return m.attention }},
	{"unrestored", "Noch nie wiederhergestellt", func(m browserMachineItem) bool { return !m.restored }},
}

func (b *browserUI) machineList(w http.ResponseWriter, r *http.Request, c state.VaultCaller, v *browserView, data machineData, query url.Values, fail func(int, string)) {
	filter := slices.IndexFunc(machineFilters, func(f machineFilter) bool { return f.key == query.Get("filter") })
	order, down := strings.CutPrefix(query.Get("sort"), "-")
	v.Query = query.Get("q")
	if filter < 0 || !contains([]string{"", "id", "state", "last", "bytes", "next", "size"}, order) || down && order == "" {
		fail(400, "Ungültige Listenparameter.")
		return
	}
	if v.Query != "" && !identifiers.Valid(v.Query) {
		fail(400, "Suche benötigt eine öffentliche ID oder deren Präfix.")
		return
	}
	link := func(set, value string) string {
		q := url.Values{}
		for _, k := range []string{"q", "filter", "sort"} {
			if query.Get(k) != "" {
				q.Set(k, query.Get(k))
			}
		}
		q.Set(set, value)
		if value == "" {
			q.Del(set)
		}
		if len(q) == 0 {
			return v.ListPath
		}
		return v.ListPath + "?" + q.Encode()
	}
	view := &browserMachinesView{Search: len(data.machines) > 0}
	connections := b.agentConnections(r, c, *v)
	observed, _ := b.observedBuckets()
	states := map[string]machineState{}
	var items []browserMachineItem
	for _, m := range data.machines {
		states[m.ID] = m.Current
		item := browserMachineItem{ID: m.ID, Kind: platformLabel(m.Kind), Last: v.Text("noch keins"), backupBytes: -2, attention: m.Current.needsAttention(), lastAt: m.LastOK, Connection: agentConnectionLabel(connections, *v, m.ID)}
		item.State, item.StateText = machineStateText(m.Current)
		item.StateText = v.Text(item.StateText)
		if m.LastOK > 0 {
			item.Last = v.shortDate(time.Unix(m.LastOK, 0))
			item.Stats, item.HasBackup = v.backupStats(m.LastStat), true
			if item.backupBytes = -1; item.Stats.Known {
				item.backupBytes = m.LastStat.TotalBytes
			}
		}
		item.nextAt, item.Next = data.next(*v, m.ID)
		if item.bytes, item.sized = data.size(b, m.ID, observed); item.sized {
			item.Size, view.ShowSize = v.size(float64(item.bytes)), true
		} else {
			item.Size = v.Text("Nicht gemessen")
		}
		for _, night := range m.Nights[len(m.Nights)-stripNights:] {
			item.Strip = append(item.Strip, browserNightCell{State: night.State})
		}
		item.restored = slices.ContainsFunc(data.jobs, func(j visibleJob) bool { return j.SourceID == m.ID && data.restored[j.ID] })
		items = append(items, item)
	}
	for i, f := range machineFilters {
		n := 0
		for _, item := range items {
			if f.match(item) {
				n++
			}
		}
		view.Filters = append(view.Filters, browserLink{Label: v.Text(f.label), Href: link("filter", f.key), Count: v.Number(n), Current: i == filter})
	}
	items = slices.DeleteFunc(items, func(item browserMachineItem) bool {
		return !machineFilters[filter].match(item) || !strings.HasPrefix(item.ID, v.Query)
	})
	slices.SortStableFunc(items, func(a, b browserMachineItem) int {
		n := 0
		switch order {
		case "state":
			n = cmp.Compare(machineRank(states[b.ID]), machineRank(states[a.ID]))
		case "last":
			n = cmp.Compare(a.lastAt, b.lastAt)
		case "next":
			if a.nextAt.IsZero() != b.nextAt.IsZero() { // without a start: always last
				if a.nextAt.IsZero() {
					return 1
				}
				return -1
			}
			n = a.nextAt.Compare(b.nextAt)
		case "bytes":
			n = cmp.Compare(a.backupBytes, b.backupBytes)
		case "size":
			n = cmp.Compare(a.bytes, b.bytes)
		default:
			n = strings.Compare(a.ID, b.ID)
		}
		if down {
			n = -n
		}
		return cmp.Or(n, strings.Compare(a.ID, b.ID))
	})
	for _, column := range []struct{ key, label string }{{"id", "Rechner"}, {"state", "Zustand"}, {"", "14 Nächte"}, {"last", "Letztes Backup"}, {"bytes", "Größe"}, {"next", "Nächster Lauf"}, {"size", "Im Pool"}, {"", "System"}, {"", "Verbindung"}} {
		if column.key == "size" && !view.ShowSize {
			continue
		}
		out := browserSortColumn{Label: v.Text(column.label), Number: column.key == "size" || column.key == "bytes"}
		if column.key != "" {
			active := order == column.key || order == "" && column.key == "id"
			next := column.key
			if active {
				out.Sort = "ascending"
				if down {
					out.Sort = "descending"
				} else {
					next = "-" + column.key
				}
			}
			out.Href = link("sort", next)
		}
		view.Columns = append(view.Columns, out)
	}
	from, to := v.paginate(len(items), func(page int) string { return link("page", strconv.Itoa(page)) })
	view.Rows = items[from:to]
	v.Title, v.Machines = "Rechner", view
	// With a pool of this appliance there is one way; see the part for experts.
	if v.CanManage && !b.recovery && !(v.CanConnect && b.computers != nil) {
		v.CreatePath, v.CreateLabel = "/admin/sources/new", configurationTitle("sources")
	}
	if !view.Search {
		v.Empty = b.emptyAction(*v, false)
	}
	b.render(w, 200, *v)
}

// paginate fills Page, Total, Previous and Next and returns the shown range.
func (v *browserView) paginate(total int, link func(int) string) (int, int) {
	last := max(1, (total+machinePageRows-1)/machinePageRows)
	v.Total, v.Page = total, min(max(1, v.Page), last)
	if v.Page > 1 {
		v.Previous = link(v.Page - 1)
	}
	if v.Page < last {
		v.Next = link(v.Page + 1)
	}
	from := (v.Page - 1) * machinePageRows
	return from, min(from+machinePageRows, total)
}

func platformLabel(kind string) string {
	switch kind {
	case "qnap":
		return "QNAP NAS"
	case "linux":
		return "Linux"
	case "windows":
		return "Windows"
	case "unraid":
		return "Unraid"
	}
	return kind
}

// machineDetail fills the page of one computer; false means the selected job
// does not belong to it.
func (b *browserUI) machineDetail(r *http.Request, c state.VaultCaller, v *browserView, data machineData, m machineNights, query url.Values) bool {
	var jobs, points []visibleJob
	for _, j := range data.jobs {
		if j.SourceID == m.ID {
			jobs = append(jobs, j)
		}
	}
	slices.SortFunc(jobs, newestJobFirst)
	for _, j := range jobs {
		if j.Kind == "backup" && j.State == "succeeded" {
			points = append(points, j)
		}
	}
	view := &browserMachineView{ID: m.ID, Points: v.Number(len(points)), Last: v.Text("noch keins"), History: query.Get("view") == "jobs"}
	link := func(job, tab string, page int) string {
		q := url.Values{"id": {m.ID}}
		if job != "" {
			q.Set("job", job)
		}
		if tab != "" {
			q.Set("view", tab)
		}
		if page > 1 {
			q.Set("page", strconv.Itoa(page))
		}
		return "/admin/sources/detail?" + q.Encode()
	}

	selected := query.Get("job")
	if selected == "" {
		if i := slices.IndexFunc(jobs, func(j visibleJob) bool { return j.Kind == "backup" && j.State != "queued" }); i >= 0 {
			selected = jobs[i].ID
		}
	}
	if selected != "" {
		i := slices.IndexFunc(jobs, func(j visibleJob) bool { return j.ID == selected })
		if i < 0 {
			return false
		}
		job := v.machineJob(jobs[i], data.restored)
		if slices.ContainsFunc(b.restorePoints(c, *v, data.jobs), func(p restorePoint) bool { return p.job.ID == job.ID }) {
			job.RestoreHref = "/admin/restores/new?point=" + url.QueryEscape(job.ID)
		}
		view.Job = &job
	}

	var summary browserSummary
	summary.nightRows(*v, data.nights, []machineNights{m})
	view.Days, view.Nights = summary.Days, summary.Machines[0].Cells
	for i, night := range m.Nights {
		cell := &view.Nights[i]
		cell.Href = ""
		if night.JobID != "" {
			cell.Href, cell.Current = link(night.JobID, query.Get("view"), 1), night.JobID == selected
		}
	}

	if m.LastOK > 0 {
		view.Last = v.shortDate(time.Unix(m.LastOK, 0))
	}
	_, view.Next = data.next(*v, m.ID)
	observed, _ := b.observedBuckets()
	if size, ok := data.size(b, m.ID, observed); ok {
		view.Size = v.size(float64(size))
	}
	view.Facts = []browserFact{{Label: "System", Value: platformLabel(m.Kind)}, {Label: "Verbindung", Value: agentConnectionLabel(b.agentConnections(r, c, *v), *v, m.ID)}}
	for _, p := range data.inventory.Policies {
		if p.SourceID != m.ID {
			continue
		}
		run := planRun(p, data.facts)
		plan := browserMachinePlan{ID: p.ID, Target: p.TargetID, Detail: planRunText(*v, run)}
		plan.Run = v.CanManage && !b.recovery && (run.State == PlanNext || run.State == PlanManual)
		view.Plans = append(view.Plans, plan)
	}

	tab, shown := "", points
	if view.History {
		tab, shown = "jobs", jobs
	}
	view.Tabs = []browserLink{
		{Label: v.Text("Wiederherstellungspunkte"), Href: link(query.Get("job"), "", 1), Count: v.Number(len(points)), Current: !view.History},
		{Label: v.Text("Verlauf"), Href: link(query.Get("job"), "jobs", 1), Count: v.Number(len(jobs)), Current: view.History},
	}
	from, to := v.paginate(len(shown), func(page int) string { return link(query.Get("job"), tab, page) })
	for _, j := range shown[from:to] {
		row := v.machineJob(j, data.restored)
		row.Select = link(j.ID, tab, v.Page)
		view.Rows = append(view.Rows, row)
	}
	v.Title, v.Machine = m.ID, view
	return true
}

// newestJobFirst puts unfinished jobs first and jobs that ended before the
// store recorded times last.
func newestJobFirst(a, b visibleJob) int {
	open := func(j visibleJob) int {
		if j.State == "succeeded" || j.State == "failed" {
			return 0
		}
		return 1
	}
	return cmp.Or(open(b)-open(a), cmp.Compare(b.FinishedAt, a.FinishedAt), strings.Compare(b.ID, a.ID))
}

func (v browserView) machineJob(j visibleJob, restored map[string]bool) browserMachineJob {
	out := browserMachineJob{ID: j.ID, Kind: v.Text(jobKindLabel(j.Kind)), State: j.State, StateText: v.Status(j.State), Plan: j.PolicyID, Target: strings.Join(j.Targets, ", "), Restored: restored[j.ID]}
	switch {
	case j.State == "succeeded" || j.State == "failed":
		out.At = v.Text("Zeit unbekannt")
		if j.FinishedAt > 0 {
			out.At = v.shortDate(time.Unix(j.FinishedAt, 0))
		}
	default:
		out.At = out.StateText
	}
	if j.Kind == "backup" && j.State == "succeeded" {
		stats := v.backupStats(j.Stats)
		out.Stats = &stats
	}
	if j.FailureClass != "" {
		out.Cause = v.Text(failureStageLabel(j.FailureStage)) + ": " + v.Text(failureClassLabel(j.FailureClass))
	}
	return out
}
