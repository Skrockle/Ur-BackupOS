package server

import (
	"errors"
	"net/http"
	"net/url"
	"time"

	"ur-backupos/internal/state"
)

// browserFactorView carries a pending TOTP secret for enrollment. It is shown
// as text only: the console's CSP allows no images, and the secret is new on
// every visit until a code confirms it.
type browserFactorView struct {
	Secret, URI string
}

// serveAccounts is the console on the separate web listener with console
// accounts (#105, stage 2). The browser presents no client certificate: a
// password (plus TOTP once enrolled) opens a bounded session, and every
// request re-authenticates the session's console credential against the
// store, so a revoked or expired account loses access at once.
func (b *browserUI) serveAccounts(w http.ResponseWriter, r *http.Request) {
	browserHeaders(w)
	v := browserView{Language: browserLanguage(r), Theme: browserTheme(r), Palette: browserPalette(r), Recovery: b.recovery, Page: 1}
	fail := func(status int, message string) {
		v.Title = "Zugriff prüfen"
		v.Error = message
		v.Notice = ""
		v.Factor = nil
		b.render(w, status, v)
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
		b.accountLogin(w, r, v, fail)
		return
	}
	now := time.Now()
	credential, ok := b.sessions.SessionCredential(r)
	if !ok {
		http.Redirect(w, r, "/admin/login", 303)
		return
	}
	principal, err := b.store.AuthenticateIdentity(r.Context(), credential, now)
	if err != nil {
		// Revoked, expired or replaced: the cookie no longer opens anything.
		_ = b.store.NoteIdentityDenial(r.Context(), state.Denied{Fingerprint: credential, Reason: state.DeniedSession}, now)
		http.Redirect(w, r, "/admin/login", 303)
		return
	}
	c := state.VaultCaller{Principal: principal, Fingerprint: credential}
	pending, err := b.store.ConsoleFactorPending(r.Context(), credential)
	if err != nil {
		http.Redirect(w, r, "/admin/login", 303)
		return
	}
	if pending && r.URL.Path != "/admin/factor" && r.URL.Path != "/admin/logout" {
		http.Redirect(w, r, "/admin/factor", 303)
		return
	}
	if r.URL.Path == "/admin/factor" {
		if !pending {
			http.Redirect(w, r, "/admin/overview", 303)
			return
		}
		b.accountFactor(w, r, c, v, fail)
		return
	}
	b.serveMode(w, r, c, nil)
}

func (b *browserUI) accountLogin(w http.ResponseWriter, r *http.Request, v browserView, fail func(int, string)) {
	v.Title = "Verwaltung öffnen"
	v.Login, v.PasswordLogin, v.AccountLogin = true, true, true
	if r.URL.RawQuery != "" {
		fail(400, "Anmeldeparameter sind nicht erlaubt.")
		return
	}
	if r.Method == "GET" {
		b.render(w, 200, v)
		return
	}
	if !browserForm(w, r, "username", "password", "code") {
		fail(400, "Ungültiges Anmeldeformular.")
		return
	}
	// Login has no session token yet: a foreign page must not be able to
	// spend the account's failure budget, so the origin must be our own.
	if origins := r.Header.Values("Origin"); len(origins) != 1 || origins[0] != "https://"+b.host {
		fail(403, "Formularschutz ungültig. Seite neu öffnen.")
		return
	}
	session, err := b.store.ConsoleLogin(r.Context(), r.PostForm.Get("username"), r.PostForm.Get("password"), r.PostForm.Get("code"), time.Now())
	if err != nil {
		// One message for unknown account, wrong password, wrong code and
		// lockout: the response must not tell which one it was.
		fail(401, "Anmeldung abgelehnt. Angaben prüfen oder nach mehreren Fehlversuchen fünf Minuten warten.")
		return
	}
	c := state.VaultCaller{Principal: session.Principal, Fingerprint: session.Credential}
	if status, message := b.openSession(w, r, c); status != 0 {
		fail(status, message)
		return
	}
	target := "/admin/overview"
	if session.NeedsFactor {
		target = "/admin/factor"
	}
	http.Redirect(w, r, target, 303)
}

// accountFactor enrolls the second factor. Confirming it ends the session:
// the account then signs in again with password and code, so no session
// that was opened by password alone ever reaches the console.
func (b *browserUI) accountFactor(w http.ResponseWriter, r *http.Request, c state.VaultCaller, v browserView, fail func(int, string)) {
	v.Principal = c.Principal
	v.CSRF = csrfCookie(r)
	if r.URL.RawQuery != "" {
		fail(400, "Ungültiger Verwaltungsaufruf.")
		return
	}
	if r.Method == "GET" {
		if v.CSRF == "" || b.sessions.Check(r, c.Fingerprint, false) != nil {
			http.Redirect(w, r, "/admin/login", 303)
			return
		}
		uri, err := b.store.BeginConsoleFactor(r.Context(), c.Fingerprint, time.Now())
		if err != nil {
			fail(409, "Einrichtung nicht möglich. Erneut anmelden.")
			return
		}
		u, err := url.Parse(uri)
		if err != nil {
			fail(409, "Einrichtung nicht möglich. Erneut anmelden.")
			return
		}
		v.Title = "Authenticator-App einrichten"
		v.Factor = &browserFactorView{Secret: u.Query().Get("secret"), URI: uri}
		b.render(w, 200, v)
		return
	}
	if b.updates.trial() {
		fail(409, trialLocked)
		return
	}
	if !browserForm(w, r, "csrf", "code", "password", "password2") {
		fail(400, "Ungültiges Verwaltungsformular.")
		return
	}
	submitted := r.PostForm.Get("csrf")
	if v.CSRF == "" || submitted != v.CSRF {
		fail(403, "Formularschutz ungültig. Seite neu öffnen.")
		return
	}
	r.Header.Set("X-CSRF-Token", submitted)
	if b.sessions.Check(r, c.Fingerprint, true) != nil {
		fail(403, "Sitzung oder Formularschutz ungültig. Erneut anmelden.")
		return
	}
	// The start password was shown on a console or passed on: enrollment
	// replaces it, so it never opens the console again.
	if r.PostForm.Get("password") != r.PostForm.Get("password2") {
		fail(400, "Die neuen Passwörter stimmen nicht überein.")
		return
	}
	if err := b.store.ConfirmConsoleFactor(r.Context(), c.Fingerprint, r.PostForm.Get("code"), r.PostForm.Get("password"), time.Now()); err != nil {
		if errors.Is(err, state.ErrConsoleLogin) {
			fail(401, "Code ungültig. Neuen Code aus der App eingeben.")
			return
		}
		if errors.Is(err, state.ErrConsolePassword) {
			fail(400, "Neues Passwort ungültig: 12 bis 256 Zeichen und anders als das bisherige.")
			return
		}
		fail(409, "Einrichtung nicht möglich. Erneut anmelden.")
		return
	}
	cookie, err := b.sessions.End(r, c.Fingerprint)
	if err == nil {
		http.SetCookie(w, &cookie)
		cookie.Name = csrfCookieName
		http.SetCookie(w, &cookie)
	}
	v.CSRF = ""
	v.Title = "Verwaltung öffnen"
	v.Login, v.PasswordLogin, v.AccountLogin = true, true, true
	v.Notice = "Zweiter Faktor und neues Passwort eingerichtet. Bitte mit dem neuen Passwort und Code neu anmelden."
	b.render(w, 200, v)
}
