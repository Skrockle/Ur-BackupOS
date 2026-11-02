package server

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"net/url"
	"strings"
	"ur-backupos/internal/access"
	"ur-backupos/internal/literalpaths"
	"ur-backupos/internal/state"
)

func (b *browserUI) restoreRoute(w http.ResponseWriter, r *http.Request, c state.VaultCaller, v *browserView, fail func(int, string)) bool {
	if !strings.HasPrefix(r.URL.Path, "/admin/restores/") {
		return false
	}
	if !contains([]string{"/admin/restores/new", "/admin/restores/preview", "/admin/restores/create"}, r.URL.Path) {
		fail(404, "Diese Verwaltungsseite ist nicht verfügbar.")
		return true
	}
	if !v.CanRestore {
		fail(403, "Restore benötigt ein freigegebenes Ziel und passende Wiederherstellungsrechte.")
		return true
	}
	if r.URL.RawQuery != "" || (r.Method == "GET" && r.URL.Path != "/admin/restores/new") {
		fail(400, "Ungültiger Verwaltungsaufruf.")
		return true
	}
	snapshot, err := b.store.Snapshot(r.Context())
	if err != nil {
		fail(503, "Zustand konnte nicht geladen werden. Seite erneut öffnen.")
		return true
	}
	points := []browserOption{{Value: "", Label: "Bitte auswählen"}}
	destinations := []browserOption{{Value: "", Label: "Bitte auswählen"}}
	seen := map[string]bool{}
	visible := map[string]bool{}
	for _, row := range visibleBrowserJobs(snapshot, c.Principal) {
		visible[row.ID] = true
	}
	for _, job := range snapshot.Jobs {
		if !visible[job.ID] || job.Kind != "backup" || job.State != "succeeded" {
			continue
		}
		matched := false
		for _, binding := range b.jobs.restoreDestinations {
			if binding.PolicyID() != job.PolicyID || !c.Principal.Allows(access.RestoreNew, access.Scope{SourceID: binding.SourceID(), RepositoryIDs: []string{binding.RepositoryID()}}) {
				continue
			}
			matched = true
			if !seen[binding.ID()] {
				destinations = append(destinations, browserOption{Value: binding.ID(), Label: binding.ID()})
				seen[binding.ID()] = true
			}
		}
		if matched {
			points = append(points, browserOption{Value: job.ID, Label: job.ID})
		}
	}
	f := &browserConfigurationForm{Heading: "Wiederherstellung", Role: "Neues isoliertes Ziel", Action: "/admin/restores/preview", Back: "/admin/jobs", Submit: "Vorschau prüfen", Fields: []browserField{{Name: "id", Hidden: true}, {Name: "point", Label: "Sicherungspunkt", Hint: "Erfolgreichen Backupauftrag auswählen.", Options: points}, {Name: "destination", Label: "Restoreziel", Hint: "Das Ziel muss zum gewählten Sicherungspunkt passen.", Options: destinations}, {Name: "paths", Label: "Dateien und Verzeichnisse", Hint: "Ein relativer Pfad je Zeile, maximal 32. Namen werden wörtlich verwendet. Ein Punkt (.) wählt die ganze Quelle.", Multiline: true}}}
	if b.jobs.catalogEnabled {
		f.AlternateAction = "/admin/restores/catalog/load"
		f.AlternateLabel = "Dateikatalog laden"
	}
	v.Form = f
	v.Title = "Wiederherstellung vorbereiten"
	v.Section = "restores"
	if len(points) == 1 {
		v.Notice = "Noch kein passender Sicherungspunkt mit Restoreziel verfügbar."
		f.Disabled = true
	}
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
	v.Notice = "Die Vorschau legt nichts an. Vor der Ausführung werden Sicherungspunkt und Dateiauswahl erneut geprüft."
	f.Heading = "Auswahl bestätigen"
	f.Action = "/admin/restores/create"
	f.Submit = "Restoreauftrag anlegen"
	f.AlternateAction = "/admin/restores/new"
	f.AlternateLabel = "Auswahl ändern"
	f.Facts = append(f.Facts, browserFact{Label: "Quelle", Value: preview.SourceID}, browserFact{Label: "Sicherungsziel", Value: preview.RepositoryID})
	for i := range f.Fields {
		if !f.Fields[i].Hidden {
			f.Fields[i].ReadOnly = true
			f.Fields[i].Options = nil
		}
	}
	f.Fields[3].Value = strings.Join(preview.Paths, "\n")
	b.render(w, 200, *v)
	return true
}
