// Package server: the maintenance workspace. The prune flow admits durable
// prune jobs over the shared owner; the admission is never a deletion
// permission — the native execution stays gated by the runner, the resource
// locks and the fresh retention computation.
package server

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/identifiers"
	"ur-backupos/internal/state"
)

// pruneRoute serves the maintenance workspace: the queued prune jobs, the
// retention pins and the admission form. Administrator-only for v1; the
// RestoreOverwrite-style scoped admission stays a documented reserve.
func (b *browserUI) pruneRoute(w http.ResponseWriter, r *http.Request, c state.VaultCaller, v *browserView, fail func(int, string)) bool {
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/admin/"), "/")
	if len(parts) == 0 || parts[0] != "prune" {
		return false
	}
	if len(parts) > 2 || (len(parts) == 2 && parts[1] != "new") {
		fail(404, "Diese Verwaltungsseite ist nicht verfügbar.")
		return true
	}
	if c.Principal.Role != access.Administrator {
		fail(403, "Wartung benötigt einen Administrator.")
		return true
	}
	snapshot, err := b.store.Snapshot(r.Context())
	if err != nil {
		fail(503, "Zustand konnte nicht geladen werden. Seite erneut öffnen.")
		return true
	}
	if len(parts) == 1 {
		return false
	}
	// /admin/prune/new: the durable admission form. The recovery mode blocks
	// mutations.
	if b.recovery {
		fail(403, "Wartung ist im Recoverybetrieb gesperrt.")
		return true
	}
	form := &browserConfigurationForm{Action: "/admin/prune/new", Back: "/admin/prune", Submit: "Auftrag aufnehmen"}
	form.Fields = []browserField{
		{Name: "policy", Label: "Sicherungsplan", Hint: "Kennung eines registrierten Sicherungsplans."},
		{Name: "window", Label: "Schutzfenster", Hint: "Dauer wie 168h oder 30d-artig in Stunden; mindestens eine Stunde."},
		{Name: "keep", Label: "Behaltene Punkte", Hint: "Anzahl der neuesten Punkte, die unabhängig vom Alter behalten werden; 0 deaktiviert die Quote."},
	}
	v.Title = "Wartungsauftrag aufnehmen"
	v.ListPath = "/admin/prune"
	v.Form = form
	if r.Method == "GET" {
		if r.URL.RawQuery != "" {
			fail(400, "Ungültiger Verwaltungsaufruf.")
			return true
		}
		b.render(w, 200, *v)
		return true
	}
	values := map[string]string{}
	for i := range v.Form.Fields {
		field := &v.Form.Fields[i]
		field.Value = r.PostForm.Get(field.Name)
		values[field.Name] = field.Value
	}
	setError := func(name, message string) {
		for i := range v.Form.Fields {
			if v.Form.Fields[i].Name == name {
				v.Form.Fields[i].Error = message
			}
		}
		v.Error = "Eingaben prüfen. Der Auftrag wurde nicht aufgenommen."
	}
	policy := values["policy"]
	if !identifiers.Valid(policy) {
		setError("policy", "Eine gültige Plan-Kennung ist erforderlich.")
	} else {
		found := false
		for _, p := range snapshot.Policies {
			if p.ID == policy {
				found = true
			}
		}
		if !found {
			setError("policy", "Dieser Sicherungsplan ist nicht registriert.")
		}
	}
	window, err := time.ParseDuration(values["window"])
	if err != nil || window < time.Hour {
		setError("window", "Ein Schutzfenster ab einer Stunde ist erforderlich.")
	}
	keep := -1
	if values["keep"] == "" {
		setError("keep", "Eine Anzahl behaltener Punkte ist erforderlich.")
	} else if parsed, err := strconv.Atoi(values["keep"]); err != nil || parsed < 0 {
		setError("keep", "Eine nicht-negative Anzahl ist erforderlich.")
	} else {
		keep = parsed
	}
	if v.Error != "" {
		b.render(w, 400, *v)
		return true
	}
	sum := make([]byte, 16)
	if _, err := rand.Read(sum); err != nil {
		fail(503, "Auftrag konnte nicht aufgenommen werden. Seite erneut öffnen.")
		return true
	}
	id := hex.EncodeToString(sum)
	if err := b.store.CreatePruneRequest(r.Context(), c, id, policy, window, keep); err != nil {
		setError("policy", "Der Auftrag wurde vom Zustand abgewiesen.")
		b.render(w, 409, *v)
		return true
	}
	http.Redirect(w, r, "/admin/prune", 303)
	return true
}
