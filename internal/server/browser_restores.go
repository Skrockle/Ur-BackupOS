package server

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/identifiers"
	"ur-backupos/internal/literalpaths"
	"ur-backupos/internal/state"
)

// browserRestoreView is the way through a restore: computer, point, files,
// destination. Missing says why there is none yet.
type browserRestoreView struct {
	Source                    string
	Machines                  []string
	Days                      []browserNight
	Nights                    []browserNightCell
	Point, Paths, Destination *browserField
	Preview                   bool
	Selection                 []string
	Missing                   []browserSetupStep
}

// restorePoint is a good backup with the destinations of its plan.
type restorePoint struct {
	job          visibleJob
	destinations []string
}

// restorePoints lists what the caller may restore, the newest first.
func (b *browserUI) restorePoints(c state.VaultCaller, v browserView, jobs []visibleJob) []restorePoint {
	if !v.CanRestore {
		return nil
	}
	var points []restorePoint
	for _, job := range jobs {
		if job.Kind != "backup" || job.State != "succeeded" {
			continue
		}
		p := restorePoint{job: job}
		for _, binding := range b.jobs.restoreDestinations {
			if binding.PolicyID() == job.PolicyID && c.Principal.Allows(access.RestoreNew, access.Scope{SourceID: binding.SourceID(), RepositoryIDs: []string{binding.RepositoryID()}}) {
				p.destinations = append(p.destinations, binding.ID())
			}
		}
		if len(p.destinations) > 0 {
			points = append(points, p)
		}
	}
	slices.SortFunc(points, func(a, b restorePoint) int { return newestJobFirst(a.job, b.job) })
	return points
}

func (v browserView) restoreHeadline(job visibleJob) string {
	at := v.Text("Zeit unbekannt")
	if job.FinishedAt > 0 {
		at = v.shortDate(time.Unix(job.FinishedAt, 0))
	}
	return job.SourceID + ", " + v.Text("Stand") + " " + at
}

// restoreStage fills the heading with the computers and the nights of the
// chosen one. Only a night with a restorable point is a link.
func (b *browserUI) restoreStage(v *browserView, view *browserRestoreView, data machineData, points []restorePoint, chosen restorePoint) {
	v.Headline, view.Source = v.restoreHeadline(chosen.job), chosen.job.SourceID
	restorable := map[string]bool{}
	for _, p := range points {
		restorable[p.job.ID] = true
		if !contains(view.Machines, p.job.SourceID) {
			view.Machines = append(view.Machines, p.job.SourceID)
		}
	}
	slices.Sort(view.Machines)
	for _, m := range data.machines {
		if m.ID != view.Source {
			continue
		}
		var summary browserSummary
		summary.nightRows(*v, data.nights, []machineNights{m})
		view.Days, view.Nights = summary.Days, summary.Machines[0].Cells
		for i, night := range m.Nights {
			cell := &view.Nights[i]
			cell.Href, cell.Current = "", night.JobID == chosen.job.ID
			if restorable[night.JobID] {
				cell.Href = "/admin/restores/new?point=" + url.QueryEscape(night.JobID)
			}
		}
	}
}

// restoreMissing lists the conditions of a restore in the order they are met.
func (b *browserUI) restoreMissing(v browserView, data machineData) []browserSetupStep {
	allowed := v.Principal.Role == access.Administrator || v.Principal.Role == access.BackupOperator
	destinations := b.jobs != nil && b.jobs.restoreAutomatic && len(b.jobs.restoreDestinations) > 0
	backup := slices.ContainsFunc(data.jobs, func(j visibleJob) bool { return j.Kind == "backup" && j.State == "succeeded" })
	var steps []browserSetupStep
	add := func(label string, done bool, yes, no, href string) {
		step := browserSetupStep{Label: v.Text(label), Done: done, Detail: v.Text(no), Href: href}
		if done {
			step.Detail, step.Href = v.Text(yes), ""
		}
		steps = append(steps, step)
	}
	setup := ""
	if v.CanConnect {
		setup = connectPath
	}
	if b.recovery {
		add("Betriebsart", false, "", "Recoverybetrieb · ausschließlich lesend", "")
	}
	add("Berechtigung", allowed, "Vorhanden", "Administrator oder Backup-Operator nötig", "")
	add("Rechner", len(data.machines) > 0, "registriert", "Noch kein Rechner registriert", setup)
	add("Restoreziel", destinations, "Vorhanden", "Entsteht beim Einrichten eines Rechners", setup)
	add("Backup", backup, "Vorhanden", "Noch kein erfolgreiches Backup", "/admin/plans")
	if allowed && destinations && backup {
		add("Backup mit Restoreziel", false, "", "Kein Backup gehört zu einem Restoreziel Ihres Bereichs", "")
	}
	// One way at a time: the later steps need this one.
	if i := slices.IndexFunc(steps, func(s browserSetupStep) bool { return s.Href != "" }); i >= 0 {
		steps[i].Next = true
	}
	return steps
}

// FileSize is the size of a file in a catalog.
func (v browserView) FileSize(n uint64) string { return v.size(float64(n)) }

func (b *browserUI) restoreRoute(w http.ResponseWriter, r *http.Request, c state.VaultCaller, v *browserView, fail func(int, string)) bool {
	if !strings.HasPrefix(r.URL.Path, "/admin/restores/") {
		return false
	}
	if !contains([]string{"/admin/restores/new", "/admin/restores/preview", "/admin/restores/create"}, r.URL.Path) {
		fail(404, "Diese Verwaltungsseite ist nicht verfügbar.")
		return true
	}
	if !v.CanRestore && r.Method != "GET" {
		fail(403, "Restore benötigt ein freigegebenes Ziel und passende Wiederherstellungsrechte.")
		return true
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	valid := err == nil && (r.Method == "POST" && r.URL.RawQuery == "" || r.Method == "GET" && r.URL.Path == "/admin/restores/new")
	for k, values := range query {
		valid = valid && contains([]string{"source", "point"}, k) && len(values) == 1 && identifiers.Valid(values[0])
	}
	if !valid {
		fail(400, "Ungültiger Verwaltungsaufruf.")
		return true
	}
	data, err := b.machineData(r, c)
	if err != nil {
		fail(503, "Zustand konnte nicht geladen werden. Seite erneut öffnen.")
		return true
	}
	v.Section = "restores"
	v.Title = "Wiederherstellen"
	view := &browserRestoreView{}
	v.Restore = view
	points := b.restorePoints(c, *v, data.jobs)
	if len(points) == 0 && r.Method == "GET" {
		view.Missing = b.restoreMissing(*v, data)
		b.render(w, 200, *v)
		return true
	}
	wanted, source := query.Get("point"), query.Get("source")
	if r.Method == "POST" {
		wanted = r.PostForm.Get("point")
	}
	selected := slices.IndexFunc(points, func(p restorePoint) bool {
		if wanted != "" {
			return p.job.ID == wanted && (source == "" || p.job.SourceID == source)
		}
		return source == "" || p.job.SourceID == source
	})
	if selected < 0 && r.Method == "GET" {
		fail(404, "Objekt nicht gefunden oder nicht für Ihren Bereich freigegeben.")
		return true
	}
	f := &browserConfigurationForm{Heading: "Dateien", Action: "/admin/restores/preview", Back: "/admin/jobs", Submit: "Vorschau prüfen", Fields: []browserField{{Name: "id", Hidden: true}, {Name: "point", Label: "Stand"}, {Name: "destination", Label: "Restoreziel", Options: []browserOption{{Value: "", Label: "Bitte auswählen"}}}, {Name: "paths", Label: "Dateien und Verzeichnisse", Hint: "Ein relativer Pfad je Zeile, maximal 32. Namen werden wörtlich verwendet. Ein Punkt (.) wählt alles."}}}
	view.Point, view.Destination, view.Paths = &f.Fields[1], &f.Fields[2], &f.Fields[3]
	if selected >= 0 {
		chosen := points[selected]
		b.restoreStage(v, view, data, points, chosen)
		for _, p := range points {
			if p.job.SourceID != chosen.job.SourceID {
				continue
			}
			label := p.job.ID
			if p.job.FinishedAt > 0 {
				label = v.UnixDate(p.job.FinishedAt) + " · " + p.job.PolicyID
			}
			view.Point.Options = append(view.Point.Options, browserOption{Value: p.job.ID, Label: label})
			for _, id := range p.destinations {
				if !slices.ContainsFunc(view.Destination.Options, func(o browserOption) bool { return o.Value == id }) {
					view.Destination.Options = append(view.Destination.Options, browserOption{Value: id, Label: id})
				}
			}
		}
		view.Point.Value = chosen.job.ID
		if len(chosen.destinations) == 1 {
			view.Destination.Value = chosen.destinations[0]
		}
	}
	if b.jobs.catalogEnabled {
		f.AlternateAction = "/admin/restores/catalog/load"
		f.AlternateLabel = "Dateikatalog laden"
	}
	v.Form = f
	if r.Method == "GET" {
		var id [16]byte
		if _, err := rand.Read(id[:]); err != nil {
			fail(503, "Ansicht nicht verfügbar")
			return true
		}
		f.Fields[0].Value = "restore-" + hex.EncodeToString(id[:])
		f.Facts = []browserFact{{Label: "Auftragskennung", Value: f.Fields[0].Value}}
		b.render(w, 200, *v)
		return true
	}
	for i := range f.Fields {
		field := &f.Fields[i]
		field.Value = r.PostForm.Get(field.Name)
		if len(field.Options) > 0 && field.Value != "" {
			present := false
			for _, option := range field.Options {
				present = present || option.Value == field.Value
			}
			if !present {
				field.Options = append(field.Options, browserOption{Value: field.Value, Label: field.Value})
			}
		}
	}
	f.Facts = []browserFact{{Label: "Auftragskennung", Value: f.Fields[0].Value}}
	if r.URL.Path == "/admin/restores/new" {
		f.Unsaved = true
		code := 200
		if v.Error != "" {
			code = 422
			f.Fields[3].Error = "Gültige relative Pfade ohne Leerzeilen eingeben."
		}
		b.render(w, code, *v)
		return true
	}
	paths := strings.Split(strings.TrimSuffix(strings.ReplaceAll(r.PostForm.Get("paths"), "\r\n", "\n"), "\n"), "\n")
	if _, selectionErr := literalpaths.CanonicalPaths(paths); selectionErr != nil {
		v.Error = "Auswahl prüfen. Es wurde kein Restoreauftrag angelegt."
		f.Fields[3].Error = "Gültige relative Pfade ohne Leerzeilen eingeben."
		b.render(w, 422, *v)
		return true
	}
	view.Machines = nil // the point is fixed now
	binding, err := b.jobs.resolveRestoreDestination(r.Context(), b.store, r.PostForm.Get("point"), r.PostForm.Get("destination"), paths)
	var preview state.RestorePreview
	if err == nil {
		preview, err = b.store.PreviewRestoreSelection(r.Context(), c, r.PostForm.Get("point"), paths, binding)
	}
	if err != nil {
		v.Error = "Auswahl prüfen. Es wurde kein Restoreauftrag angelegt."
		f.Fields[1].Error = "Sicherungspunkt, passendes Ziel und gültige relative Pfade prüfen."
		b.render(w, 422, *v)
		return true
	}
	if r.URL.Path == "/admin/restores/create" {
		id := r.PostForm.Get("id")
		if b.store.CreateRestoreSelection(r.Context(), c, id, preview.PointJobID, preview.Paths, binding) != nil {
			v.Error = "Auftrag konnte nicht bestätigt werden. Die Auftragskennung vor erneutem Anlegen in der Auftragsliste prüfen."
			b.render(w, 409, *v)
			return true
		}
		http.Redirect(w, r, "/admin/jobs/detail?id="+url.QueryEscape(id), 303)
		return true
	}
	v.Title = "Restorevorschau"
	f.Heading = "Restorevorschau"
	f.Action = "/admin/restores/create"
	f.Submit = "Restoreauftrag anlegen"
	f.AlternateAction = "/admin/restores/new"
	f.AlternateLabel = "Auswahl ändern"
	f.Facts = append(f.Facts, browserFact{Label: "Rechner", Value: preview.SourceID}, browserFact{Label: "Sicherungsziel", Value: preview.RepositoryID}, browserFact{Label: "Sicherungspunkt", Value: preview.PointJobID}, browserFact{Label: "Restoreziel", Value: r.PostForm.Get("destination")})
	view.Preview, view.Selection = true, preview.Paths
	f.Fields[3].Value = strings.Join(preview.Paths, "\n")
	b.render(w, 200, *v)
	return true
}
