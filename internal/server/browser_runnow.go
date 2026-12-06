package server

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"net/url"

	"ur-backupos/internal/state"
)

// runNowPage queues one backup job for an existing plan. It only inserts a
// queued job: the dispatch owner, the agent and the completion owner decide
// everything else, so a queued job is never shown as a finished backup.
func (b *browserUI) runNowPage(w http.ResponseWriter, r *http.Request, v browserView, fail func(int, string)) {
	if !v.CanManage || b.recovery || r.Method != http.MethodPost {
		fail(http.StatusForbidden, "Sichern benötigt Administratorrechte im Normalbetrieb.")
		return
	}
	policy := r.PostForm.Get("id")
	snapshot, err := b.store.Snapshot(r.Context())
	if err != nil {
		fail(http.StatusServiceUnavailable, "Zustand konnte nicht geladen werden. Seite erneut öffnen.")
		return
	}
	found := false
	for _, p := range snapshot.Policies {
		found = found || p.ID == policy
	}
	if !found {
		fail(http.StatusNotFound, "Objekt nicht gefunden oder nicht für Ihren Bereich freigegeben.")
		return
	}
	var raw [12]byte
	if _, err := rand.Read(raw[:]); err != nil {
		fail(http.StatusServiceUnavailable, "Ansicht nicht verfügbar")
		return
	}
	id := "backup-" + hex.EncodeToString(raw[:])
	if err := b.store.Enqueue(r.Context(), state.Job{ID: id, PolicyID: policy}); err != nil {
		fail(http.StatusConflict, "Auftrag konnte nicht angelegt werden. Auftragsliste prüfen.")
		return
	}
	http.Redirect(w, r, "/admin/jobs/detail?id="+url.QueryEscape(id), http.StatusSeeOther)
}
