package server

import (
	"bytes"
	"context"
	"crypto/x509"
	"embed"
	"encoding/base64"
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"ur-backupos/internal/hostmetrics"

	"ur-backupos/internal/access"
	"ur-backupos/internal/identifiers"
	"ur-backupos/internal/load"
	"ur-backupos/internal/state"
	"ur-backupos/internal/storageprov"
)

//go:embed web/*
var browserAssets embed.FS
var browserTemplates = template.Must(template.New("page.html").ParseFS(browserAssets, "web/*.html"))

const csrfCookieName = "__Host-urbackupos-csrf"

type browserUI struct {
	sessions               *access.Sessions
	store                  *state.Store
	host                   string
	agentEndpoint          func(time.Time) (AgentEndpoint, error)
	recovery, managed      bool
	jobs                   *localJobService
	plans                  *agentPlanOwner
	agentPackage           *agentPackage // programs for a computer
	computers              *computerSetupOwner
	pairs                  *pairOwner      // nil without an own web listener
	localPlans             map[string]bool // plans of a server profile, without agent
	remotePlans            map[string]bool // plans of the separate agent profile
	poolCA                 string
	storageObservationFile string
	hostMetrics            atomic.Pointer[hostmetrics.Sampler]
	diskObserver           storageprov.Runner
	poolHealth             *poolHealthWatch
	diskHealthFile         string
	bucketUsageFile        string
	notify                 *notifier
	codes                  chan struct{}                                               // recovery codes on their way
	ledgerUse              func(context.Context, time.Time) ([]state.LedgerUse, error) // tests only
	firewall               *firewallHandoff
	poolSpool              *poolHandoff
	logins                 loginSteps    // right passwords that lack their code
	limit                  *sessionLimit // when the console signs out by itself
	quota                  *quotaHandoff
	network                *networkHandoff
	power                  *powerHandoff
	services               serviceReader
	certificates           *certificateOwner
	diagnostics            diagnosticsOffer
	hostSetup              *hostHandoff
	updates                *updateHandoff
	search                 *updateSearch
	restored               *restoredGate
	config                 *configHandoff
	journal                journalReader
	accounts               bool // console accounts are enabled
	setupOver              atomic.Bool
	recoveryKey            *recoveryKeyOffer
	targetBuckets          map[string][]string
	roots                  *x509.CertPool
	bindings               map[string]access.Principal
}
type browserRow struct {
	Cells     []string
	Href      string
	ID        string
	Alternate string
	Revoke    bool
}
type browserView struct {
	Title, Section, CSRF, Error, Notice, Query, Previous, Next             string
	Principal                                                              access.Principal
	PasswordLogin, AccountLogin                                            bool
	Factor                                                                 *browserFactorView
	Login, Recovery, CanManage, CanAudit, Overview, AuditBound, AuditKnown bool
	Columns                                                                []string
	Rows                                                                   []browserRow
	Empty                                                                  browserFact // the button of an empty list
	OneWay                                                                 bool        // computers come by the one page that connects them
	Total, Page                                                            int
	Identity                                                               *state.IdentityMetadata
	Progress                                                               state.AuditInfo
	Language, Theme, Palette                                               string
	Summary                                                                browserSummary
	Headline                                                               string // heading, when it says more than the title
	Denied                                                                 int64
	Workspace                                                              *browserWorkspace
	Form                                                                   *browserConfigurationForm
	Setup                                                                  bool
	ShowDenials                                                            bool
	Pools                                                                  []state.JobPool
	ListPath, CreatePath, CreateLabel, StateFilter                         string
	CanRestore, CanStorage                                                 bool
	Storage                                                                *browserStorageView
	System                                                                 *browserSystemView
	Firewall                                                               *browserFirewallView
	Network                                                                *browserNetworkView
	Power                                                                  *browserPowerView
	Services                                                               *browserServicesView
	Certificates                                                           *browserCertificatesView
	Diagnostics                                                            *browserDiagnosticsView
	Update                                                                 *browserUpdateView
	Config                                                                 *browserConfigView
	Notify                                                                 *browserNotifyView
	Trial                                                                  bool // a new version runs on trial
	Host                                                                   *browserHostView
	Journal                                                                *browserJournalView
	Zone                                                                   *time.Location // of every date; nil is UTC
	Users                                                                  *browserUsersView
	Accounts                                                               bool // signed in with a console account
	HasFactor, FactorHint                                                  bool // its second factor; the hint that it is missing
	First                                                                  *browserSetupView
	Forgot                                                                 *browserForgotView
	ForgotOffer                                                            bool // the way by mail exists
	LoginCode, LoginEnded                                                  bool // the second step; the session ended by itself
	LoginNext                                                              string
	Pool                                                                   *browserPoolView
	Activities                                                             *browserActivities
	Activity                                                               int // what runs, for the head of the page
	ActivityKnown                                                          bool
	Live                                                                   bool   // asked by the open page itself, see browser_live.go
	LiveView                                                               string // where the page asks for its current state
	Agents                                                                 *browserAgentsView
	CanConnect                                                             bool
	Machines                                                               *browserMachinesView
	Machine                                                                *browserMachineView
	Restore                                                                *browserRestoreView
	FindMachines                                                           []browserFindItem
}

func newBrowserUI(origin string, store *state.Store, recovery, managed bool) (*browserUI, error) {
	sessions, err := access.NewSessions(origin)
	if err != nil {
		return nil, err
	}
	u, _ := url.Parse(origin)
	return &browserUI{sessions: sessions, store: store, host: u.Host, recovery: recovery, managed: managed, codes: make(chan struct{}, recoverySending)}, nil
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
	b.markRestored(&v)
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
	limit := int64(4096)
	if r.URL.Path == invitePath || r.URL.Path == connectPath || r.URL.Path == configReleasePath || strings.HasPrefix(r.URL.Path, "/admin/users/") {
		limit = 20 << 10
	}
	if contains([]string{"/admin/restores/new", "/admin/restores/preview", "/admin/restores/create", "/admin/restores/catalog/load", "/admin/restores/catalog/browse"}, r.URL.Path) {
		limit = 64 << 10
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	if r.ParseForm() != nil {
		return false
	}
	for k, v := range r.PostForm {
		multiple := userScopeField(r.URL.Path, k, len(v)) || (r.URL.Path == "/admin/pools/new" && k == "policy" && len(v) >= 1 && len(v) <= 32) || ((r.URL.Path == "/admin/storage/pool/plan" || r.URL.Path == "/admin/storage/pool/create") && k == "serial" && len(v) >= 1 && len(v) <= 32) || (r.URL.Path == configReleasePath && k == "locked" && len(v) <= 256)
		if (len(v) != 1 && !multiple) || !contains(allowed, k) {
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

func browserHeaders(w http.ResponseWriter) {
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; script-src 'self'; connect-src 'self'; font-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
	// Native POST navigations serialize Origin as null under no-referrer.
	// strict-origin preserves CSRF origin proof without disclosing paths/query.
	w.Header().Set("Referrer-Policy", "strict-origin")
	w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
}

func browserAsset(path string) bool {
	return path == "/admin/app.css" || path == "/admin/app.js" || path == "/admin/archivo.woff2"
}

// serveBrowserAsset writes a static asset; false means the request is invalid.
func serveBrowserAsset(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != "GET" || r.URL.RawQuery != "" || r.ContentLength != 0 || len(r.TransferEncoding) != 0 {
		return false
	}
	name := "app.css"
	kind := "text/css; charset=utf-8"
	if r.URL.Path == "/admin/app.js" {
		name = "app.js"
		kind = "text/javascript; charset=utf-8"
	}
	if r.URL.Path == "/admin/archivo.woff2" {
		name = "archivo.woff2"
		kind = "font/woff2"
		// Public OFL font without user data; all other responses stay no-store.
		w.Header().Set("Cache-Control", "private, max-age=86400")
	}
	data, _ := browserAssets.ReadFile("web/" + name)
	w.Header().Set("Content-Type", kind)
	_, _ = w.Write(data)
	return true
}

const (
	listPageSize = 25
	maxListPage  = 1 << 16 // a full ledger has 41944
)

// ledgerPage reads one page of a security ledger, the last one if the asked
// page is behind the end.
func ledgerPage[E any](v *browserView, read func(state.AuditQuery) ([]E, int, error)) ([]E, int, error) {
	for {
		events, total, err := read(state.AuditQuery{Prefix: v.Query, Skip: (v.Page - 1) * listPageSize, Limit: listPageSize})
		if err != nil || len(events) > 0 || v.Page == 1 {
			return events, total, err
		}
		v.Page = max(1, min(v.Page-1, (total+listPageSize-1)/listPageSize))
	}
}

// evidenceProblem names why a sign-in could not be recorded.
func evidenceProblem(err error) string {
	if errors.Is(err, state.ErrLedgerFull) {
		return "Das Sicherheitsprotokoll ist voll. Anmeldung und Sicherungen sind gesperrt."
	}
	return "Anmeldung konnte nicht dauerhaft protokolliert werden. Erneut versuchen."
}

// openSession issues the session cookies for an authenticated caller and
// records the login; a non-zero status reports why no session was opened.
func (b *browserUI) openSession(w http.ResponseWriter, r *http.Request, c state.VaultCaller) (int, string) {
	cookie, csrf, err := b.sessions.Issue(r, c.Fingerprint)
	if err != nil {
		return 403, "Anmeldung nicht möglich. Ursprung, Zertifikat oder Sitzungslimit prüfen."
	}
	var evidence error
	if !b.recovery {
		evidence = b.store.RecordBrowserEvent(r.Context(), c, "browser.login")
	}
	if evidence != nil {
		// Roll back the provisional session when durable login evidence fails.
		rollback := r.Clone(r.Context())
		rollback.Header = r.Header.Clone()
		rollback.Header.Del("Cookie")
		rollback.AddCookie(&cookie)
		rollback.Header.Set("X-CSRF-Token", csrf)
		_, _ = b.sessions.End(rollback, c.Fingerprint)
		return 503, evidenceProblem(evidence)
	}
	http.SetCookie(w, &cookie)
	cookie.Name = csrfCookieName
	cookie.Value = csrf
	http.SetCookie(w, &cookie)
	return 0, ""
}

func (b *browserUI) serve(w http.ResponseWriter, r *http.Request, c state.VaultCaller) {
	b.serveMode(w, r, c, nil)
}

// serveMode serves the console; a non-nil gate is the TEST-ONLY password login
// for a connection without client certificate (see TestPasswordLogin).
func (b *browserUI) serveMode(w http.ResponseWriter, r *http.Request, c state.VaultCaller, gate *passwordGate) {
	browserHeaders(w)
	v := browserView{Language: browserLanguage(r), Theme: browserTheme(r), Palette: browserPalette(r), CanAudit: c.Principal.Role == access.Administrator || c.Principal.Role == access.Auditor, Principal: c.Principal, Recovery: b.recovery, CanManage: c.Principal.Allows(access.ManageIdentities, access.Scope{}), Page: 1}
	v.Zone = b.zone()
	v.Trial = b.updates.trial()
	v.CanStorage = c.Principal.Allows(access.ManageStorage, access.Scope{})
	v.CanConnect = b.agentConnectable(v)
	v.Accounts = b.accounts && !b.recovery && gate == nil && r.TLS != nil && len(r.TLS.PeerCertificates) == 0
	if v.Accounts {
		var err error
		if _, v.HasFactor, err = b.store.ConsoleSecurity(r.Context(), c.Fingerprint); err != nil {
			http.Redirect(w, r, "/admin/login", 303)
			return
		}
	}
	v.FactorHint = b.factorHint(r, v)
	v.CanRestore = !b.recovery && b.jobs != nil && b.jobs.restoreAutomatic && (c.Principal.Role == access.Administrator || c.Principal.Role == access.BackupOperator)
	fail := func(status int, message string) {
		if status == 403 && !b.recovery {
			_ = b.store.NoteIdentityDenial(r.Context(), state.Denied{ID: c.Principal.ID, Reason: state.DeniedAccess}, time.Now())
		}
		v.Title = "Zugriff prüfen"
		v.Error = message
		v.Notice = ""
		v.Columns = nil
		v.Rows = nil
		v.Overview = false
		v.Identity = nil
		v.Restore = nil
		v.Update, v.Power, v.Config, v.Services, v.Certificates, v.Diagnostics = nil, nil, nil, nil, nil, nil
		v.Headline = ""
		b.render(w, status, v)
	}
	if c.Principal.Validate() != nil || (c.Principal.Role != access.Administrator && c.Principal.Role != access.BackupOperator && c.Principal.Role != access.Auditor) {
		fail(403, "Diese Rolle hat keinen Zugang zur Verwaltung.")
		return
	}
	if !b.sessions.Serves(r.Host) || r.URL.RawPath != "" || len(r.URL.RawQuery) > 256 || r.URL.ForceQuery {
		fail(400, "Ungültiger Verwaltungsaufruf.")
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		allow := "GET, POST"
		if r.URL.Path == "/admin/storage" || r.URL.Path == "/admin/system" {
			allow = "GET"
		}
		w.Header().Set("Allow", allow)
		fail(405, "Diese Methode ist nicht verfügbar.")
		return
	}
	if browserAsset(r.URL.Path) {
		if !serveBrowserAsset(w, r) {
			fail(400, "Ungültiger Assetaufruf.")
		}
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
		v.PasswordLogin = gate != nil
		if r.Method == "GET" {
			b.render(w, 200, v)
			return
		}
		allowed := []string{}
		if gate != nil {
			allowed = []string{"username", "password"}
		}
		if !browserForm(w, r, allowed...) {
			fail(400, "Ungültiges Anmeldeformular.")
			return
		}
		if gate != nil {
			ok, locked := gate.check(r.PostForm.Get("username"), r.PostForm.Get("password"))
			if locked {
				v.PasswordLogin = true
				fail(429, "Zu viele Anmeldeversuche. Bitte eine Minute warten.")
				return
			}
			if !ok {
				v.PasswordLogin = true
				fail(401, "Benutzername oder Passwort falsch.")
				return
			}
		}
		if status, message := b.openSession(w, r, c); status != 0 {
			fail(status, message)
			return
		}
		http.Redirect(w, r, "/admin/overview", 303)
		return
	}
	v.CSRF = csrfCookie(r)
	if v.Live = liveQuestion(r); v.Live && (v.CSRF == "" || b.sessions.Peek(r, c.Fingerprint) != nil) {
		http.Error(w, "session ended", http.StatusUnauthorized)
		return
	}
	// A restart ends the trial; the old version then runs again.
	if v.Trial && r.Method == "POST" && r.URL.Path != "/admin/logout" && !strings.HasPrefix(r.URL.Path, "/admin/system/power/") {
		fail(409, trialLocked)
		return
	}
	if r.Method == "POST" && r.URL.Path == "/admin/system/updates/upload" {
		b.updateUpload(w, r, c, v, fail)
		return
	}
	if r.Method == "POST" && r.URL.Path == configUploadPath {
		b.configUpload(w, r, c, v, fail)
		return
	}
	if r.Method == "POST" {
		fields, known := userFields(r.URL.Path)
		if !known {
			fields, known = firewallFields(r.URL.Path)
		}
		if !known {
			fields, known = hostFields(r.URL.Path)
		}
		if !known {
			fields, known = updateFields(r.URL.Path)
		}
		if !known {
			fields, known = configFormFields(r.URL.Path)
		}
		if !known {
			fields, known = certificateFields(r.URL.Path)
		}
		if !known {
			fields, known = notifyFields(r.URL.Path)
		}
		if !known {
			fields = browserAllowedFields(r.URL.Path)
		}
		read := browserForm
		if r.URL.Path == connectPath && strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
			read = browserFileForm
		}
		if !read(w, r, fields...) {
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
	} else if !v.Live {
		if v.CSRF == "" || b.sessions.Check(r, c.Fingerprint, false) != nil {
			http.Redirect(w, r, "/admin/login", 303)
			return
		}
	}
	if r.Method == http.MethodGet {
		v.LiveView = r.URL.RequestURI()
	}
	if !v.Live {
		v.FindMachines = b.findMachines(r.Context(), v)
	}
	b.countActivities(r.Context(), &v)
	if r.URL.Path == activityPath {
		b.activityPage(w, r, v, fail)
		return
	}
	if r.URL.Path == "/admin/storage" {
		b.storagePage(w, r, c, v, fail)
		return
	}
	if r.URL.Path == "/admin/storage/pool" || r.URL.Path == "/admin/storage/pool/plan" || r.URL.Path == "/admin/storage/pool/reset" || r.URL.Path == "/admin/storage/pool/create" {
		b.poolPage(w, r, v, fail)
		return
	}
	if r.URL.Path == "/admin/setup/firewall" || r.URL.Path == "/admin/setup/firewall/apply" {
		b.firewallPage(w, r, c, v, fail)
		return
	}
	if r.URL.Path == "/admin/system/network" || strings.HasPrefix(r.URL.Path, "/admin/system/network/") {
		b.networkPage(w, r, c, v, fail)
		return
	}
	if r.URL.Path == "/admin/system/journal" {
		b.journalPage(w, r, v, fail)
		return
	}
	if r.URL.Path == "/admin/system/host" || strings.HasPrefix(r.URL.Path, "/admin/system/host/") {
		b.hostPage(w, r, c, v, fail)
		return
	}
	if r.URL.Path == "/admin/system/power" || strings.HasPrefix(r.URL.Path, "/admin/system/power/") {
		b.powerPage(w, r, c, v, fail)
		return
	}
	if r.URL.Path == certificatesPath || strings.HasPrefix(r.URL.Path, certificatesPath+"/") {
		b.certificatesPage(w, r, c, v, fail)
		return
	}
	if r.URL.Path == diagnosticsPath || strings.HasPrefix(r.URL.Path, diagnosticsPath+"/") {
		b.diagnosticsPage(w, r, c, v, fail)
		return
	}
	if r.URL.Path == servicesPath || strings.HasPrefix(r.URL.Path, servicesPath+"/") {
		b.servicesPage(w, r, c, v, fail)
		return
	}
	if r.URL.Path == "/admin/system/updates" || strings.HasPrefix(r.URL.Path, "/admin/system/updates/") {
		b.updatesPage(w, r, c, v, fail)
		return
	}
	if r.URL.Path == configPath || strings.HasPrefix(r.URL.Path, configPath+"/") {
		b.configPage(w, r, c, v, fail)
		return
	}
	if r.URL.Path == notifyPath || strings.HasPrefix(r.URL.Path, notifyPath+"/") {
		b.notifyPage(w, r, c, v, fail)
		return
	}
	if r.URL.Path == "/admin/users" || strings.HasPrefix(r.URL.Path, "/admin/users/") {
		b.usersPage(w, r, c, v, fail)
		return
	}
	if r.URL.Path == "/admin/targets/quota" {
		b.targetQuotaPage(w, r, v, fail)
		return
	}
	if r.URL.Path == abandonPath {
		b.abandonPage(w, r, c, v, fail)
		return
	}
	if r.URL.Path == "/admin/plans/run" {
		b.runNowPage(w, r, v, fail)
		return
	}
	if r.URL.Path == connectPath || r.URL.Path == invitePath || strings.HasPrefix(r.URL.Path, connectPath+"/") {
		b.connectPage(w, r, c, v, fail)
		return
	}
	if r.URL.Path == "/admin/system" {
		b.systemPage(w, r, v, fail)
		return
	}
	if r.URL.Path == "/admin/energy" {
		if !v.CanManage || r.Method != "GET" || r.URL.RawQuery != "" {
			fail(403, "Konfiguration benötigt einen Administrator außerhalb des Recoverybetriebs.")
			return
		}
		observation, err := b.store.PowerObservation(r.Context(), time.Now())
		if err != nil {
			fail(503, "Zustand konnte nicht geladen werden. Seite erneut öffnen.")
			return
		}
		next := v.Text("Kein Termin hinterlegt")
		if observation.NextWorkAt != nil {
			next = v.Date(*observation.NextWorkAt)
		}
		v.Title = "Stromsparbetrieb"
		v.Section = "energy"
		v.Workspace = &browserWorkspace{ID: "Stromsparbetrieb", Kind: "", Back: "/admin/overview", BackLabel: "Übersicht", Description: "Energieplanung ist lesend. Automatisches Schlafen und Ausschalten benötigen eine qualifizierte Aufweck- und Wiederanlaufkette.", Facts: []browserFact{{Label: "Betriebsmodus", Value: "Nicht aktiviert"}, {Label: "Nächste fällige Arbeit", Value: next}, {Label: "Warteschlange", Value: v.Number(observation.Queued)}, {Label: "Auf späteres Poolfenster verschoben", Value: v.Number(observation.DeferredQueued)}, {Label: "Verpasstes Startfenster", Value: v.Number(observation.MissedPoolWindows)}, {Label: "Aktive Aufträge", Value: v.Number(observation.Active)}, {Label: "Belegte Ressourcen", Value: v.Number(observation.Locks)}, {Label: "Aktuelle Leistungsaufnahme", Value: "Nicht gemessen"}}}
		b.render(w, 200, v)
		return
	}
	if b.poolRoute(w, r, c, &v, fail) {
		return
	}
	if b.catalogRoute(w, r, c, &v, fail) {
		return
	}
	if b.pruneRoute(w, r, c, &v, fail) {
		return
	}
	if b.restoreRoute(w, r, c, &v, fail) {
		return
	}
	if b.machineRoute(w, r, c, &v, fail) {
		return
	}
	if b.workspaceRoute(w, r, c, &v, fail) {
		return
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
		if !contains([]string{"q", "page", "state"}, k) || len(values) != 1 {
			fail(400, "Ungültige Listenparameter.")
			return
		}
	}
	v.StateFilter = query.Get("state")
	if _, present := query["state"]; present && (r.URL.Path != "/admin/jobs" || !contains([]string{"queued", "running", "failed", "reconciling", "succeeded", "attention"}, v.StateFilter)) {
		fail(400, "Ungültiger Auftragsfilter.")
		return
	}
	v.Query = query.Get("q")
	if v.Query != "" && !identifiers.Valid(v.Query) {
		fail(400, "Suche benötigt eine öffentliche ID oder deren Präfix.")
		return
	}
	if raw := query.Get("page"); raw != "" {
		v.Page, err = strconv.Atoi(raw)
		if err != nil || v.Page < 1 || v.Page > maxListPage {
			fail(400, "Ungültige Seite.")
			return
		}
	}
	hasPlans := false
	total := -1 // of the ledgers, which are read page by page
	switch r.URL.Path {
	case "/":
		http.Redirect(w, r, "/admin/overview", 303)
		return
	case "/admin/overview":
		if r.URL.RawQuery != "" {
			fail(400, "Übersicht benötigt keine Parameter.")
			return
		}
		v.Title = "Übersicht"
		v.Section = "overview"
		v.Overview = true
		v.Progress, err = b.store.AuditStatus(r.Context())
		if err == nil {
			err = b.overview(r.Context(), &v, c)
		}
	case "/admin/pools":
		if !v.CanManage {
			fail(403, "Jobpools benötigen Administrationsrechte.")
			return
		}
		if !load.HostCountersAvailable(r.Context()) {
			v.Notice = "Hostmessung unvollständig: CPU-, RAM-, Netzwerk- und PSI-I/O-Zähler werden benötigt. Neue Poolstarts bleiben gesperrt."
		}
		v.Section = "pools"
		v.ListPath = "/admin/pools"
		v.Title = "Jobpools"
		v.Columns = []string{"Jobpool", "Startfenster", "Backuppläne", "Maximal parallele Jobs"}
		v.Pools, err = b.store.JobPools(r.Context())
		if !b.recovery {
			v.CreatePath = "/admin/pools/new"
			v.CreateLabel = "Jobpool anlegen"
		}
		for _, p := range v.Pools {
			v.Rows = append(v.Rows, browserRow{ID: p.ID, Href: "/admin/pools/detail?id=" + p.ID, Cells: []string{p.ID, poolWindowLabel(p), v.Number(len(p.PolicyIDs)), v.Number(p.MaxParallel)}})
		}
	case "/admin/prune":
		v.ListPath = "/admin/prune"
		v.Title = "Wartung"
		v.Columns = []string{"Auftrag", "Fenster", "Behaltene Punkte", "Zustand"}
		var inventory []state.Claim
		inventory, err = b.store.Inventory(r.Context())
		var pins []state.RetentionPin
		if err == nil {
			pins, err = b.store.RetentionPins(r.Context())
		}
		if err != nil {
			fail(503, "Zustand konnte nicht geladen werden. Seite erneut öffnen.")
			return
		}
		for _, claim := range inventory {
			if claim.Kind != "prune" {
				continue
			}
			window, keep := "", ""
			if req, e := b.store.PruneRequest(r.Context(), c, claim.ID); e == nil {
				window = req.Window.String()
				keep = v.Number(req.KeepLast)
			}
			v.Rows = append(v.Rows, browserRow{ID: claim.ID, Cells: []string{claim.ID, window, keep, v.Text(claim.State)}})
		}
		for _, pin := range pins {
			v.Rows = append(v.Rows, browserRow{ID: pin.ID, Cells: []string{pin.SnapshotID, v.Text("Pin"), pin.Reason, v.Text(pin.RepositoryID)}})
		}
		if c.Principal.Role == access.Administrator && !b.recovery {
			v.CreatePath = "/admin/prune/new"
			v.CreateLabel = "Wartungsauftrag aufnehmen"
		}
	case "/admin/targets", "/admin/plans":
		v.Section = strings.TrimPrefix(r.URL.Path, "/admin/")
		v.ListPath = r.URL.Path
		v.Title = workspaceTitle(v.Section)
		var snapshot state.Snapshot
		snapshot, err = b.store.Snapshot(r.Context())
		inventory := visibleInventory(snapshot, c.Principal)
		var schedules []state.Schedule
		if err == nil {
			schedules, err = b.store.Schedules(r.Context())
		}
		if v.CanManage && !b.recovery {
			v.CreatePath = r.URL.Path + "/new"
			v.CreateLabel = configurationTitle(v.Section)
		}
		switch v.Section {
		case "targets":
			v.Columns = []string{"Sicherungsziel", "Zieltyp", "Backend", "Kapazität"}
			observed, _ := b.observedBuckets()
			for _, t := range inventory.Targets {
				buckets := b.targetBuckets[t.ID]
				v.Rows = append(v.Rows, browserRow{ID: t.ID, Href: v.ListPath + "/detail?id=" + t.ID, Cells: []string{t.ID, v.Text(targetKindLabel(t.Kind, buckets)), targetBackend(v, buckets), targetCapacity(v, buckets, observed)}})
			}
		case "plans":
			v.Columns = []string{"Backupplan", "Rechner", "Sicherungsziel", "Zeitplan", "Ausführung"}
			if err == nil {
				v.Pools, err = b.store.JobPools(r.Context())
			}
			v.Rows = browserPlanRows(inventory, schedules, v, b.planRunFacts(r.Context(), c, snapshot.Jobs, schedules, v.Pools))
		}
	case "/admin/jobs":
		v.ListPath = "/admin/jobs"
		v.Title = "Aufträge"
		v.Section = "jobs"
		v.Columns = []string{"Auftrag", "Art", "Zustand", "Rechner", "Sicherungsziel"}
		var snapshot state.Snapshot
		snapshot, err = b.store.Snapshot(r.Context())
		hasPlans = len(visibleInventory(snapshot, c.Principal).Policies) > 0
		v.Rows = visibleBrowserJobs(snapshot, c.Principal)
		for i := range v.Rows {
			v.Rows[i].Href = "/admin/jobs/detail?id=" + v.Rows[i].ID
		}
	case "/admin/vault":
		v.ListPath = "/admin/vault"
		v.Title = "Schlüssel-Metadaten"
		v.Section = "vault"
		v.Columns = []string{"Referenz", "Zweck", "Version", "Rechner", "Repository"}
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
		v.ListPath = "/admin/identities"
		v.Title = "Identitäten"
		v.Section = "identities"
		v.Columns = []string{"Identität", "Rolle", "Zustand", "Rechner", "Repositories", "Aktion"}
		var identities []state.IdentityMetadata
		identities, err = b.store.ListIdentities(r.Context(), c)
		people := map[string]bool{}
		if v.Accounts && err == nil {
			var accounts []state.ConsoleAccount
			accounts, err = b.store.ConsoleAccounts(r.Context(), c, time.Now())
			for _, a := range accounts {
				people[a.ID] = true
			}
		}
		for _, m := range identities {
			v.Rows = append(v.Rows, browserRow{Cells: []string{m.ID, string(m.Role), v.Status(m.State), strings.Join(m.SourceIDs, ", "), strings.Join(m.RepositoryIDs, ", ")}, ID: m.ID, Revoke: b.managed && !b.recovery && m.State != "revoked" && !people[m.ID]})
		}
	case "/admin/audit":
		if !v.CanAudit {
			fail(403, "Die Nachweisansicht benötigt Administrator- oder Prüferrechte.")
			return
		}
		v.ListPath = "/admin/audit"
		v.Title = "Sicherheitsnachweise"
		v.Section = "audit"
		v.Columns = []string{"Sequenz", "Zeit", "Akteur", "Aktion", "Objekt", "Vorgang / Auftrag", "Ergebnis"}
		var events []state.VaultEvent
		events, total, err = ledgerPage(&v, func(q state.AuditQuery) ([]state.VaultEvent, int, error) {
			return b.store.VaultAuditPage(r.Context(), c, q)
		})
		if progress, e := b.store.AuditStatus(r.Context()); e == nil {
			v.AuditKnown, v.AuditBound = true, progress.WitnessRequired
		}
		for _, e := range events {
			result := "bestätigt"
			if !e.Accepted {
				result = "abgelehnt"
			}
			v.Rows = append(v.Rows, browserRow{Cells: []string{strconv.Itoa(e.Sequence), v.Date(e.Occurred), e.Actor, auditAction(v, e), auditSubject(v, e), auditDetail(v, e), v.Text(result)}, ID: e.Subject, Alternate: e.JobID})
		}
	case "/admin/identity-audit":
		if !v.CanManage {
			fail(403, "Die globale Nachweisansicht benötigt Administrationsrechte.")
			return
		}
		v.ListPath = "/admin/identity-audit"
		v.Title = "Identitätsnachweise"
		v.Section = "audit"
		v.Columns = []string{"Zeit", "Akteur", "Aktion", "Identität"}
		var audit state.IdentityAudit
		_, total, err = ledgerPage(&v, func(q state.AuditQuery) ([]state.IdentityEvent, int, error) {
			var n int
			var e error
			audit, n, e = b.store.IdentityAuditPage(r.Context(), q)
			return audit.Events, n, e
		})
		v.Denied = audit.Denied
		v.ShowDenials = true
		v.Notice = "Dieser Zähler enthält keine Eingabewerte."
		for _, e := range audit.Events {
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
		if v.StateFilter != "" && (v.Section != "jobs" || len(row.Cells) < 3 || (v.StateFilter == "attention" && row.Cells[2] != "failed" && row.Cells[2] != "reconciling") || (v.StateFilter != "attention" && row.Cells[2] != v.StateFilter)) {
			continue
		}
		if v.Query == "" || strings.HasPrefix(row.ID, v.Query) || strings.HasPrefix(row.Alternate, v.Query) {
			filtered = append(filtered, row)
		}
	}
	v.Total, v.Rows = len(filtered), filtered
	if total >= 0 {
		v.Total = total // the state already chose the page
	}
	last := max(1, (v.Total+listPageSize-1)/listPageSize)
	v.Page = min(v.Page, last)
	if total < 0 {
		start := (v.Page - 1) * listPageSize
		v.Rows = filtered[start:min(start+listPageSize, len(filtered))]
	}
	pageURL := func(page int) string {
		q := url.Values{}
		if v.Query != "" {
			q.Set("q", v.Query)
		}
		if v.StateFilter != "" {
			q.Set("state", v.StateFilter)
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
	if v.Total == 0 && v.Query == "" && v.StateFilter == "" {
		if v.Empty = b.emptyAction(v, hasPlans); v.Empty.Href != "" {
			v.CreatePath = ""
		}
	}
	b.render(w, 200, v)
}
