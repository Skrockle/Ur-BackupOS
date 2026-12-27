package server

import (
	"encoding/hex"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"ur-backupos/internal/literalpaths"
	native "ur-backupos/internal/restic"
	"ur-backupos/internal/state"
)

// browserCatalog is a form variant: the existing form/session/CSRF, pending,
// unsaved-input and locale owners remain authoritative for the whole workflow.
type browserCatalog struct {
	View              native.CatalogView
	Paths             []string
	CurrentSelectable bool
}

func browserSelection(raw string) ([]string, error) {
	if raw == "" {
		return nil, nil
	}
	return literalpaths.CanonicalPaths(strings.Split(strings.TrimSuffix(strings.ReplaceAll(raw, "\r\n", "\n"), "\n"), "\n"))
}
func browserCatalogID(draft string) string {
	suffix, ok := strings.CutPrefix(draft, "restore-")
	decoded, err := hex.DecodeString(suffix)
	if !ok || err != nil || len(decoded) != 16 || hex.EncodeToString(decoded) != suffix {
		return ""
	}
	return "catalog-" + suffix
}

// Return through the existing preparation owner, carrying no catalog fields as
// restore authority. Failed manual selection keeps the literal input editable.
func (b *browserUI) catalogPreparation(w http.ResponseWriter, r *http.Request, c state.VaultCaller, v *browserView, fail func(int, string), rawPaths string) bool {
	next := r.Clone(r.Context())
	u := *r.URL
	u.Path = "/admin/restores/new"
	next.URL = &u
	next.PostForm = url.Values{"csrf": {r.PostForm.Get("csrf")}, "id": {r.PostForm.Get("id")}, "point": {r.PostForm.Get("point")}, "destination": {r.PostForm.Get("destination")}, "paths": {rawPaths}}
	next.Form = next.PostForm
	return b.restoreRoute(w, next, c, v, fail)
}

func (b *browserUI) catalogRoute(w http.ResponseWriter, r *http.Request, c state.VaultCaller, v *browserView, fail func(int, string)) bool {
	if r.URL.Path != "/admin/restores/catalog/load" && r.URL.Path != "/admin/restores/catalog/browse" {
		return false
	}
	if !v.CanRestore || !b.jobs.catalogEnabled {
		fail(403, "Dateikatalog benötigt ein freigegebenes Profil und passende Wiederherstellungsrechte.")
		return true
	}
	reader, ok := b.jobs.adapter.(catalogResultReader)
	if !ok {
		fail(503, "Dateikatalog ist derzeit nicht verfügbar.")
		return true
	}
	if r.Method != "POST" || r.URL.RawQuery != "" {
		fail(400, "Ungültiger Verwaltungsaufruf.")
		return true
	}
	values := r.PostForm
	id := values.Get("id")
	catalog := browserCatalogID(id)
	if catalog == "" {
		fail(400, "Ungültiger Verwaltungsaufruf.")
		return true
	}
	paths, err := browserSelection(values.Get("paths"))
	if err != nil {
		if r.URL.Path == "/admin/restores/catalog/load" {
			v.Error = "Auswahl prüfen. Es wurde kein Restoreauftrag angelegt."
			return b.catalogPreparation(w, r, c, v, fail, values.Get("paths"))
		}
		fail(422, "Auswahl prüfen. Es wurde kein Restoreauftrag angelegt.")
		return true
	}
	directory, offset := ".", 0
	if r.URL.Path == "/admin/restores/catalog/load" {
		binding, e := b.jobs.resolvePointDestination(r.Context(), b.store, values.Get("point"), values.Get("destination"))
		if e != nil || b.store.CreateCatalogRequest(r.Context(), c, catalog, values.Get("point"), binding) != nil {
			fail(409, "Katalogauftrag konnte nicht bestätigt werden. Dieselbe Kennung prüfen oder eine neue Restorevorbereitung öffnen.")
			return true
		}
	} else {
		if values.Get("catalog") != catalog {
			fail(404, "Dateikatalog ist derzeit nicht verfügbar.")
			return true
		}
		directory = values.Get("directory")
		parsed, e := strconv.Atoi(values.Get("at"))
		if e != nil || parsed < 0 || parsed > 100000 || strconv.Itoa(parsed) != values.Get("at") {
			fail(400, "Ungültiger Verwaltungsaufruf.")
			return true
		}
		offset = parsed
	}
	intent, err := b.store.CatalogRequest(r.Context(), c, catalog)
	if err != nil || intent.PointJobID != values.Get("point") || intent.DestinationID != values.Get("destination") {
		fail(404, "Dateikatalog ist derzeit nicht verfügbar.")
		return true
	}
	// Every hidden navigation value is untrusted. The native owner validates the
	// relative directory and offset, and freshly rechecks scope/result/binding.
	result, err := reader.CatalogResult(r.Context(), c, catalog, &directory, offset)
	if err != nil {
		fail(404, "Dateikatalog ist derzeit nicht verfügbar.")
		return true
	}
	action, value := "", ""
	for _, name := range []string{"add", "remove", "open", "page", "use"} {
		if vs, present := values[name]; present {
			if action != "" || len(vs) != 1 || vs[0] == "" {
				fail(400, "Ungültiger Verwaltungsaufruf.")
				return true
			}
			action, value = name, vs[0]
		}
	}
	code := 200
	if action != "" {
		if result.Status != "available" || result.Directory == nil {
			code = 409
		} else {
			page := result.Directory
			valid := false
			switch action {
			case "open":
				valid = value == page.Parent && page.Parent != ""
				for _, entry := range page.Entries {
					valid = valid || (entry.Path == value && entry.Type == "dir")
				}
				if valid {
					directory = value
					offset = 0
				}
			case "page":
				n, e := strconv.Atoi(value)
				valid = e == nil && n >= 0 && strconv.Itoa(n) == value && (n == page.PreviousOffset || n == page.NextOffset)
				if valid {
					offset = n
				}
			case "add":
				valid = value == page.Directory
				for _, entry := range page.Entries {
					valid = valid || (entry.Path == value && entry.Selectable)
				}
				if valid {
					candidate := append(append([]string(nil), paths...), value)
					var e error
					candidate, e = literalpaths.CanonicalPaths(candidate)
					if e != nil {
						v.Error = "Auswahl ist zu groß oder enthält einen nicht unterstützten Namen. Auswahl verkleinern."
						code = 422
					} else {
						paths = candidate
					}
				}
			case "remove":
				candidate := []string{}
				for _, p := range paths {
					if p == value {
						valid = true
					} else {
						candidate = append(candidate, p)
					}
				}
				if valid {
					paths = candidate
				}
			case "use":
				valid = value == "1" && len(paths) > 0
				if valid {
					return b.catalogPreparation(w, r, c, v, fail, strings.Join(paths, "\n"))
				}
			}
			if !valid {
				fail(400, "Ungültiger Verwaltungsaufruf.")
				return true
			}
			if action == "open" || action == "page" {
				result, err = reader.CatalogResult(r.Context(), c, catalog, &directory, offset)
				if err != nil {
					fail(404, "Dateikatalog ist derzeit nicht verfügbar.")
					return true
				}
			}
		}
	}
	v.Title = "Dateikatalog"
	v.Section = "restores"
	f := &browserConfigurationForm{Heading: "Dateikatalog", Role: "Dateiauswahl", FactsLabel: "Sicherungspunkt und Katalogdetails", Action: "/admin/restores/catalog/browse", Back: "/admin/jobs", Submit: "Ansicht aktualisieren", Unsaved: len(paths) > 0, Catalog: &browserCatalog{View: result, Paths: paths}, Facts: []browserFact{{Label: "Auftragskennung", Value: id}, {Label: "Sicherungspunkt", Value: intent.PointJobID}, {Label: "Restoreziel", Value: intent.DestinationID}, {Label: "Katalogauftrag", Value: catalog}}}
	for _, field := range []struct{ name, value string }{{"id", id}, {"point", intent.PointJobID}, {"destination", intent.DestinationID}, {"paths", strings.Join(paths, "\n")}, {"catalog", catalog}, {"directory", directory}, {"at", strconv.Itoa(offset)}} {
		f.Fields = append(f.Fields, browserField{Name: field.name, Value: field.value, Hidden: true})
	}
	if result.PointTime != nil {
		f.Facts = append(f.Facts, browserFact{Label: "Gesicherter Quellzeitpunkt", Value: v.Date(*result.PointTime)})
	}
	if result.Expires != nil {
		f.Facts = append(f.Facts, browserFact{Label: "Katalog gültig bis", Value: v.Date(*result.Expires)})
	}
	switch result.Status {
	case "available":
		if result.Directory == nil {
			fail(503, "Dateikatalog ist derzeit nicht verfügbar.")
			return true
		}
		if len(paths) > 0 {
			f.AlternateAction = f.Action
			f.AlternateLabel = "Auswahl übernehmen"
			f.AlternateName = "use"
			f.AlternateValue = "1"
		}
	case "expired":
		v.Notice = "Der Dateikatalog ist abgelaufen. Für einen neuen Katalog eine neue Restorevorbereitung öffnen."
	case "failed", "unavailable":
		v.Notice = "Der Dateikatalog konnte nicht geladen werden. Katalogauftrag prüfen oder eine neue Restorevorbereitung öffnen."
	default:
		v.Notice = "Der Dateikatalog wird als eigener Metadatenauftrag geladen. Ansicht bei Bedarf aktualisieren."
	}
	_, selectionErr := literalpaths.CanonicalPaths([]string{directory})
	f.Catalog.CurrentSelectable = selectionErr == nil
	v.Form = f
	v.Restore = &browserRestoreView{}
	if snapshot, e := b.store.Snapshot(r.Context()); e == nil {
		for _, job := range visibleJobs(snapshot, c.Principal) {
			if job.ID == intent.PointJobID {
				v.Headline = v.restoreHeadline(job)
			}
		}
	}
	b.render(w, code, *v)
	return true
}
