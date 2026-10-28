package server

import (
	"bytes"
	"embed"
	"encoding/base64"
	"html/template"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/identifiers"
	"ur-backupos/internal/power"
	"ur-backupos/internal/state"
)

//go:embed web/*
var browserAssets embed.FS
var browserTemplates = template.Must(template.New("page.html").ParseFS(browserAssets, "web/page.html"))

const csrfCookieName = "__Host-urbackupos-csrf"

type browserUI struct {
	sessions          *access.Sessions
	store             *state.Store
	host              string
	recovery, managed bool
}
type browserRow struct {
	Cells     []string
	ID        string
	Alternate string
	Revoke    bool
}
type browserView struct {
	Title, Section, CSRF, Error, Notice, Query, Previous, Next string
	Principal                                                  access.Principal
	Login, Recovery, CanManage, CanAudit, Overview, AuditBound bool
	Columns                                                    []string
	Rows                                                       []browserRow
	Total, Page                                                int
	Identity                                                   *state.IdentityMetadata
	Progress                                                   state.AuditInfo
	Language, Theme                                            string
	Summary                                                    browserSummary
	Energy                                                     *power.Observation
	Denied                                                     int64
}

func newBrowserUI(origin string, store *state.Store, recovery, managed bool) (*browserUI, error) {
	sessions, err := access.NewSessions(origin)
	if err != nil {
		return nil, err
	}
	u, _ := url.Parse(origin)
	return &browserUI{sessions, store, u.Host, recovery, managed}, nil
}
func csrfCookie(r *http.Request) string {
	value := ""
	count := 0
	for _, c := range r.Cookies() {
		if c.Name == csrfCookieName {
			count++
			value = c.Value
		}
	}
	decoded, err := base64.RawURLEncoding.DecodeString(value)
	if count != 1 || err != nil || len(decoded) != 32 || base64.RawURLEncoding.EncodeToString(decoded) != value {
		return ""
	}
	return value
}
func (b *browserUI) render(w http.ResponseWriter, status int, v browserView) {
	v.Title = v.Text(v.Title)
	v.Error = v.Text(v.Error)
	v.Notice = v.Text(v.Notice)
	for i := range v.Columns {
		v.Columns[i] = v.Text(v.Columns[i])
	}
	var buf bytes.Buffer
	if browserTemplates.ExecuteTemplate(&buf, "page.html", v) != nil {
		http.Error(w, v.Text("Ansicht nicht verfügbar"), 503)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = buf.WriteTo(w)
}
func browserForm(w http.ResponseWriter, r *http.Request, allowed ...string) bool {
	if r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" || len(r.Header.Values("Content-Type")) != 1 || len(r.Header.Values("X-CSRF-Token")) != 0 || r.URL.RawQuery != "" || r.URL.ForceQuery {
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if r.ParseForm() != nil {
		return false
	}
	for k, v := range r.PostForm {
		if len(v) != 1 || !contains(allowed, k) {
			return false
		}
	}
	return true
}
func contains(v []string, s string) bool {
	for _, x := range v {
		if x == s {
			return true
		}
	}
	return false
}

func (b *browserUI) serve(w http.ResponseWriter, r *http.Request, c state.VaultCaller) {
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; script-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
	// Native POST navigations serialize Origin as null under no-referrer.
	// strict-origin preserves CSRF origin proof without disclosing paths/query.
	w.Header().Set("Referrer-Policy", "strict-origin")
	w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
	v := browserView{Language: browserLanguage(r), Theme: browserTheme(r), CanAudit: c.Principal.Role == access.Administrator || c.Principal.Role == access.Auditor, Principal: c.Principal, Recovery: b.recovery, CanManage: c.Principal.Allows(access.ManageIdentities, access.Scope{}), Page: 1}
	fail := func(status int, message string) {
		if status == 403 && !b.recovery {
			_ = b.store.NoteIdentityDenial(r.Context(), time.Now())
		}
		v.Title = "Zugriff prüfen"
		v.Error = message
		v.Notice = ""
		v.Columns = nil
		v.Rows = nil
		v.Overview = false
		v.Identity = nil
		b.render(w, status, v)
	}
	if c.Principal.Validate() != nil || (c.Principal.Role != access.Administrator && c.Principal.Role != access.BackupOperator && c.Principal.Role != access.Auditor) {
		fail(403, "Diese Rolle hat keinen Zugang zur Verwaltung.")
		return
	}
	if r.Host != b.host || r.URL.RawPath != "" || len(r.URL.RawQuery) > 256 || r.URL.ForceQuery {
		fail(400, "Ungültiger Verwaltungsaufruf.")
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST")
		fail(405, "Diese Methode ist nicht verfügbar.")
		return
	}
	if r.URL.Path == "/admin/app.css" || r.URL.Path == "/admin/app.js" {
		if r.Method != "GET" || r.URL.RawQuery != "" || r.ContentLength != 0 || len(r.TransferEncoding) != 0 {
			fail(400, "Ungültiger Assetaufruf.")
			return
		}
		name := "app.css"
		kind := "text/css; charset=utf-8"
		if r.URL.Path == "/admin/app.js" {
			name = "app.js"
			kind = "text/javascript; charset=utf-8"
		}
		data, _ := browserAssets.ReadFile("web/" + name)
		w.Header().Set("Content-Type", kind)
		_, _ = w.Write(data)
		return
	}
	if r.Method == "GET" && (r.ContentLength != 0 || len(r.TransferEncoding) != 0) {
		fail(400, "GET-Anfragen dürfen keinen Inhalt tragen.")
		return
	}
	if r.URL.Path == "/admin/login" {
		v.Title = "Verwaltung öffnen"
		v.Login = true
		if r.URL.RawQuery != "" {
			fail(400, "Anmeldeparameter sind nicht erlaubt.")
			return
		}
		if r.Method == "GET" {
			b.render(w, 200, v)
			return
		}
		if !browserForm(w, r) {
			fail(400, "Ungültiges Anmeldeformular.")
			return
		}
		cookie, csrf, err := b.sessions.Issue(r, c.Fingerprint)
		if err != nil {
			fail(403, "Anmeldung nicht möglich. Ursprung, Zertifikat oder Sitzungslimit prüfen.")
			return
		}
		if !b.recovery && b.store.RecordBrowserEvent(r.Context(), c, "browser.login") != nil {
			// Roll back the provisional session when durable login evidence fails.
			rollback := r.Clone(r.Context())
			rollback.Header = r.Header.Clone()
			rollback.Header.Del("Cookie")
			rollback.AddCookie(&cookie)
			rollback.Header.Set("X-CSRF-Token", csrf)
			_, _ = b.sessions.End(rollback, c.Fingerprint)
			fail(503, "Anmeldung konnte nicht dauerhaft protokolliert werden. Erneut versuchen.")
			return
		}
		http.SetCookie(w, &cookie)
		cookie.Name = csrfCookieName
		cookie.Value = csrf
		http.SetCookie(w, &cookie)
		http.Redirect(w, r, "/admin/overview", 303)
		return
	}
	v.CSRF = csrfCookie(r)
	if r.Method == "POST" {
		if !browserForm(w, r, "csrf", "id", "confirmation") {
			fail(400, "Ungültiges Verwaltungsformular.")
			return
		}
		submitted := r.PostForm.Get("csrf")
		if v.CSRF == "" || submitted != v.CSRF {
			fail(403, "Formularschutz ungültig. Seite neu öffnen.")
			return
		}
		// This header is server-owned; incoming headers were rejected above.
		r.Header.Set("X-CSRF-Token", submitted)
		if b.sessions.Check(r, c.Fingerprint, true) != nil {
			fail(403, "Sitzung oder Formularschutz ungültig. Erneut anmelden.")
			return
		}
	} else {
		if v.CSRF == "" || b.sessions.Check(r, c.Fingerprint, false) != nil {
			http.Redirect(w, r, "/admin/login", 303)
			return
		}
	}
	if r.URL.Path == "/admin/logout" {
		if r.Method != "POST" {
			fail(405, "Abmelden benötigt ein geschütztes Formular.")
			return
		}
		cookie, err := b.sessions.End(r, c.Fingerprint)
		if err != nil {
			fail(403, "Abmeldung nicht möglich.")
			return
		}
		http.SetCookie(w, &cookie)
		cookie.Name = csrfCookieName
		http.SetCookie(w, &cookie)
		if !b.recovery && b.store.RecordBrowserEvent(r.Context(), c, "browser.logout") != nil {
			v.CSRF = ""
			fail(503, "Sitzung beendet. Der Auditabschluss konnte nicht bestätigt werden.")
			return
		}
		http.Redirect(w, r, "/admin/login", 303)
		return
	}
	if r.URL.Path == "/admin/identities/revoke" {
		if !v.CanManage || !b.managed || b.recovery {
			fail(403, "Identitätsänderungen sind in dieser Rolle oder Betriebsart gesperrt.")
			return
		}
		var id string
		if r.Method == "GET" {
			q, err := url.ParseQuery(r.URL.RawQuery)
			if err != nil || len(q) != 1 || len(q["id"]) != 1 {
				fail(400, "Eine Identitäts-ID ist erforderlich.")
				return
			}
			id = q.Get("id")
		} else {
			id = r.PostForm.Get("id")
		}
		if !identifiers.Valid(id) {
			fail(400, "Ungültige Identitäts-ID.")
			return
		}
		identities, err := b.store.ListIdentities(r.Context(), c)
		if err != nil {
			fail(503, "Identitäten sind nicht verfügbar.")
			return
		}
		for _, identity := range identities {
			if identity.ID == id {
				v.Identity = &identity
				break
			}
		}
		if v.Identity == nil {
			fail(404, "Identität nicht gefunden.")
			return
		}
		v.Title = "Identität widerrufen"
		v.Section = "identities"
		if r.Method == "POST" {
			if r.PostForm.Get("confirmation") != id {
				v.Error = "Die Bestätigung muss exakt der Identitäts-ID entsprechen."
				b.render(w, 422, v)
				return
			}
			if b.store.RevokeIdentityAuthorized(r.Context(), id, c.Principal, c.Fingerprint, c.Bootstrap, time.Now()) != nil {
				v.Error = "Widerruf nicht bestätigt. Aktuellen Zustand prüfen und erneut versuchen."
				b.render(w, 503, v)
				return
			}
			// Return to a live list. A duplicate submission is idempotent in the store.
			http.Redirect(w, r, "/admin/identities", 303)
			return
		}
		b.render(w, 200, v)
		return
	}
	if r.Method != "GET" {
		fail(405, "Für diese Ansicht sind keine Änderungen verfügbar.")
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		fail(400, "Ungültige Listenparameter.")
		return
	}
	for k, values := range query {
		if !contains([]string{"q", "page"}, k) || len(values) != 1 {
			fail(400, "Ungültige Listenparameter.")
			return
		}
	}
	v.Query = query.Get("q")
	if v.Query != "" && !identifiers.Valid(v.Query) {
		fail(400, "Suche benötigt eine öffentliche ID oder deren Präfix.")
		return
	}
	if raw := query.Get("page"); raw != "" {
		v.Page, err = strconv.Atoi(raw)
		if err != nil || v.Page < 1 || v.Page > 1000 {
			fail(400, "Ungültige Seite.")
			return
		}
	}
	switch r.URL.Path {
	case "/":
		http.Redirect(w, r, "/admin/overview", 303)
		return
	case "/admin/overview":
		if r.URL.RawQuery != "" {
			fail(400, "Übersicht benötigt keine Parameter.")
			return
		}
		v.Title = "Betriebsübersicht"
		v.Section = "overview"
		v.Overview = true
		v.Progress, err = b.store.AuditStatus(r.Context())
		v.AuditBound = v.Progress.WitnessRequired
		if err == nil {
			err = b.overview(r.Context(), &v)
		}
		if err == nil && v.CanManage {
			observation, e := b.store.PowerObservation(r.Context(), time.Now())
			err = e
			if e == nil {
				v.Energy = &observation
			}
		}
	case "/admin/jobs":
		v.Title = "Aufträge"
		v.Section = "jobs"
		v.Columns = []string{"Auftrag", "Art", "Zustand", "Quelle", "Repository"}
		var snapshot state.Snapshot
		snapshot, err = b.store.Snapshot(r.Context())
		v.Rows = visibleBrowserJobs(snapshot, c.Principal)
	case "/admin/vault":
		v.Title = "Schlüssel-Metadaten"
		v.Section = "vault"
		v.Columns = []string{"Referenz", "Zweck", "Version", "Quelle", "Repository"}
		var secrets []state.VaultSecret
		secrets, err = b.store.ListVault(r.Context(), c)
		for _, m := range secrets {
			v.Rows = append(v.Rows, browserRow{Cells: []string{m.ID, m.Purpose, strconv.Itoa(m.Version), m.SourceID, m.RepositoryID}, ID: m.ID})
		}
	case "/admin/identities":
		if !v.CanManage {
			fail(403, "Das Identitätsinventar benötigt Administrationsrechte.")
			return
		}
		v.Title = "Identitäten"
		v.Section = "identities"
		v.Columns = []string{"Identität", "Rolle", "Zustand", "Quellen", "Repositories", "Aktion"}
		var identities []state.IdentityMetadata
		identities, err = b.store.ListIdentities(r.Context(), c)
		for _, m := range identities {
			v.Rows = append(v.Rows, browserRow{Cells: []string{m.ID, string(m.Role), m.State, strings.Join(m.SourceIDs, ", "), strings.Join(m.RepositoryIDs, ", ")}, ID: m.ID, Revoke: b.managed && !b.recovery && m.State != "revoked"})
		}
	case "/admin/audit":
		if !v.CanAudit {
			fail(403, "Die Nachweisansicht benötigt Administrator- oder Prüferrechte.")
			return
		}
		v.Title = "Sicherheitsnachweise"
		v.Section = "audit"
		v.Columns = []string{"Sequenz", "Zeit (UTC)", "Akteur", "Aktion", "Objekt", "Vorgang / Auftrag", "Ergebnis"}
		var events []state.VaultEvent
		events, err = b.store.VaultAudit(r.Context(), c)
		for i := len(events) - 1; i >= 0; i-- {
			e := events[i]
			result := "bestätigt"
			if !e.Accepted {
				result = "abgelehnt"
			}
			v.Rows = append(v.Rows, browserRow{Cells: []string{strconv.Itoa(e.Sequence), v.Date(e.Occurred), e.Actor, e.Action, e.Subject, e.JobID, v.Text(result)}, ID: e.Subject, Alternate: e.JobID})
		}
	case "/admin/identity-audit":
		if !v.CanManage {
			fail(403, "Die globale Nachweisansicht benötigt Administrationsrechte.")
			return
		}
		v.Title = "Identitätsnachweise"
		v.Section = "audit"
		v.Columns = []string{"Zeit (UTC)", "Akteur", "Aktion", "Identität"}
		var audit state.IdentityAudit
		audit, err = b.store.IdentityAudit(r.Context())
		v.Denied = audit.Denied
		v.Notice = "Dieser Zähler enthält keine Eingabewerte."
		for i := len(audit.Events) - 1; i >= 0; i-- {
			e := audit.Events[i]
			v.Rows = append(v.Rows, browserRow{Cells: []string{v.Date(time.Unix(e.Occurred, 0)), e.Actor, e.Action, e.Subject}, ID: e.Subject})
		}
	default:
		fail(404, "Diese Verwaltungsseite ist nicht verfügbar.")
		return
	}
	if err != nil {
		fail(503, "Zustand konnte nicht geladen werden. Seite erneut öffnen.")
		return
	}
	filtered := make([]browserRow, 0, len(v.Rows))
	for _, row := range v.Rows {
		if v.Query == "" || strings.HasPrefix(row.ID, v.Query) || strings.HasPrefix(row.Alternate, v.Query) {
			filtered = append(filtered, row)
		}
	}
	v.Total = len(filtered)
	last := max(1, (len(filtered)+24)/25)
	v.Page = min(v.Page, last)
	start := (v.Page - 1) * 25
	v.Rows = filtered[start:min(start+25, len(filtered))]
	pageURL := func(page int) string {
		q := url.Values{}
		if v.Query != "" {
			q.Set("q", v.Query)
		}
		q.Set("page", strconv.Itoa(page))
		return r.URL.Path + "?" + q.Encode()
	}
	if v.Page > 1 {
		v.Previous = pageURL(v.Page - 1)
	}
	if v.Page < last {
		v.Next = pageURL(v.Page + 1)
	}
	b.render(w, 200, v)
}
