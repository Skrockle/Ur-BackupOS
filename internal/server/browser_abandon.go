package server

import (
	"context"
	"net/http"
	"net/url"
	"time"

	"ur-backupos/internal/identifiers"
	"ur-backupos/internal/state"
)

const abandonPath = "/admin/jobs/abandon"

// browserAbandonView is the button on the job (Ask false) and the question
// behind it.
type browserAbandonView struct {
	JobID, ExecutionID string
	Ask                bool
}

func (b *browserUI) abandonable(ctx context.Context, v browserView, id string) (state.Claim, bool) {
	if b.plans == nil || b.recovery || !v.CanManage {
		return state.Claim{}, false
	}
	return b.plans.abandonable(ctx, id)
}

func (b *browserUI) abandonPage(w http.ResponseWriter, r *http.Request, c state.VaultCaller, v browserView, fail func(int, string)) {
	if !v.CanManage || b.recovery {
		fail(http.StatusForbidden, "Einen Abbruch bestätigen nur Administratoren.")
		return
	}
	id := r.PostForm.Get("id")
	if r.Method == http.MethodGet {
		query, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil || len(query) != 1 || len(query["id"]) != 1 {
			fail(http.StatusBadRequest, "Ungültiger Verwaltungsaufruf.")
			return
		}
		id = query.Get("id")
	} else if r.Method != http.MethodPost || r.URL.RawQuery != "" {
		fail(http.StatusMethodNotAllowed, "Diese Methode ist nicht verfügbar.")
		return
	}
	if !identifiers.Valid(id) {
		fail(http.StatusBadRequest, "Eine gültige öffentliche Kennung ist erforderlich.")
		return
	}
	detail := "/admin/jobs/detail?id=" + url.QueryEscape(id)
	const closed = "Dieser Auftrag lässt sich nicht schließen."
	if r.Method == http.MethodPost && b.plans != nil && b.plans.confirmed(id) {
		http.Redirect(w, r, detail, http.StatusSeeOther)
		return
	}
	claim, ok := b.abandonable(r.Context(), v, id)
	if !ok {
		fail(http.StatusConflict, closed)
		return
	}
	status := http.StatusOK
	if r.Method == http.MethodPost {
		if r.PostForm.Get("execution") != claim.ExecutionID {
			fail(http.StatusConflict, closed)
			return
		}
		if status, v.Error = b.confirmAbandon(r, c, v, claim); v.Error == "" {
			http.Redirect(w, r, detail, http.StatusSeeOther)
			return
		}
	}
	v.Section = "jobs"
	v.ListPath = "/admin/jobs"
	v.Title = "Abbruch bestätigen"
	v.Workspace = &browserWorkspace{ID: id, Back: v.ListPath, BackLabel: "Aufträge",
		Facts:   []browserFact{{Label: "Backupplan", Value: claim.PolicyID}, {Label: "Zurückgeholte Dateien", Value: "Unvollständig und ungeprüft. Sie bleiben gespeichert, werden aber nicht verwendet."}, {Label: "Sicherung", Value: "Läuft danach wieder."}},
		Abandon: &browserAbandonView{JobID: id, ExecutionID: claim.ExecutionID, Ask: true}}
	b.render(w, status, v)
}

func (b *browserUI) confirmAbandon(r *http.Request, c state.VaultCaller, v browserView, claim state.Claim) (int, string) {
	now := time.Now().UTC()
	proven := v.Accounts || (r.TLS != nil && len(r.TLS.PeerCertificates) != 0)
	if !proven || (v.Accounts && b.store.ConfirmConsoleCode(r.Context(), c.Fingerprint, r.PostForm.Get("code"), now) != nil) {
		return http.StatusUnauthorized, "Der Code stimmt nicht oder wurde schon benutzt. Den nächsten Code aus der App eingeben."
	}
	change := state.SystemChange{Subject: "restore-abandon", Detail: claim.ID}
	if b.store.RequestSystemChange(r.Context(), c, change) != nil {
		return http.StatusServiceUnavailable, systemNotRecorded
	}
	// The steps must not stop half way because the browser went away.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 30*time.Second)
	defer cancel()
	err := b.plans.abandon(ctx, claim.ID, claim.ExecutionID, v.Principal.ID)
	_ = b.store.CompleteSystemChange(ctx, v.Principal.ID, change, err == nil, time.Now().UTC())
	if err != nil && !b.plans.confirmed(claim.ID) {
		return http.StatusConflict, "Dieser Auftrag lässt sich nicht schließen."
	}
	return http.StatusOK, ""
}
