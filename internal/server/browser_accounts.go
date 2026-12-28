package server

import (
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/boombuler/barcode/qr"

	"ur-backupos/internal/state"
)

// browserFactorView carries a pending TOTP secret for enrollment. It is new on
// every visit until a code confirms it.
type browserFactorView struct {
	Secret string
	Code   template.HTML
}

// qrCode draws the enrollment link as inline SVG: the CSP allows no images.
// The markup consists of numbers only.
func qrCode(text string) (template.HTML, error) {
	code, err := qr.Encode(text, qr.M, qr.Auto)
	if err != nil {
		return "", err
	}
	const quiet = 4
	size := code.Bounds().Dx()
	var path strings.Builder
	for y := range size {
		for x := range size {
			if r, _, _, _ := code.At(x, y).RGBA(); r == 0 {
				fmt.Fprintf(&path, "M%d %dh1v1h-1z", x+quiet, y+quiet)
			}
		}
	}
	return template.HTML(fmt.Sprintf(`<svg class="qr" viewBox="0 0 %d %[1]d" role="img" aria-label="QR-Code" shape-rendering="crispEdges"><path d="%s"/></svg>`, size+2*quiet, path.String())), nil
}

// serveAccounts is the console on the separate web listener with console
// accounts (#105, stage 2). The browser presents no client certificate: a
// password (plus TOTP if enrolled) opens a bounded session, and every
// request re-authenticates the session's console credential against the
// store, so a revoked or expired account loses access at once.
func (b *browserUI) serveAccounts(w http.ResponseWriter, r *http.Request) {
	browserHeaders(w)
	v := browserView{Language: browserLanguage(r), Theme: browserTheme(r), Palette: browserPalette(r), Recovery: b.recovery, Page: 1}
	fail := func(status int, message string) {
		v.Title = "Zugriff prüfen"
		v.Error = message
		v.Notice = ""
		v.Factor, v.First = nil, nil
		b.render(w, status, v)
	}
	if !b.sessions.Serves(r.Host) || r.URL.RawPath != "" || len(r.URL.RawQuery) > 256 || r.URL.ForceQuery {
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
	open, err := b.setupOpen(r)
	if err != nil {
		fail(503, "Zustand konnte nicht geladen werden. Seite erneut öffnen.")
		return
	}
	if r.URL.Path == setupPath && !b.recovery {
		b.setupAdmin(w, r, v, open, fail)
		return
	}
	if open {
		http.Redirect(w, r, setupPath, 303)
		return
	}
	if r.URL.Path == "/admin/login" {
		b.accountLogin(w, r, v, fail)
		return
	}
	if r.URL.Path == forgotPath || r.URL.Path == forgotNewPath {
		b.forgot(w, r, v, fail)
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
	onetime, factor, err := b.store.ConsoleSecurity(r.Context(), credential)
	if err != nil {
		http.Redirect(w, r, "/admin/login", 303)
		return
	}
	// What must happen before anything else opens: an own password, then the
	// recovery key of a new appliance.
	path := r.URL.Path
	gate, step := "", func() {}
	switch {
	case onetime:
		gate, step = startPassword, func() { b.ownStartPassword(w, r, c, v, fail) }
	case b.recoveryKey.waiting():
		gate, step = setupKeyPath, func() { b.setupKey(w, r, c, v, fail) }
	case path == factorPath || path == factorLaterPath || path == factorOffPath:
		gate, step = path, func() { b.accountFactor(w, r, c, v, factor, fail) }
	}
	v.Principal, v.CSRF = principal, csrfCookie(r)
	switch {
	case gate != "" && (path == gate || strings.HasPrefix(path, gate+"/")):
		step()
	case gate != "" && path != "/admin/logout":
		http.Redirect(w, r, gate, 303)
	case path == startPassword || path == setupKeyPath || strings.HasPrefix(path, setupKeyPath+"/"):
		http.Redirect(w, r, "/admin/overview", 303)
	default:
		b.serveMode(w, r, c, nil)
	}
}

func (b *browserUI) accountLogin(w http.ResponseWriter, r *http.Request, v browserView, fail func(int, string)) {
	v.Title = "Verwaltung öffnen"
	v.Login, v.PasswordLogin, v.AccountLogin = true, true, true
	v.ForgotOffer = b.forgotOffered(r)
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
	if !b.sessions.SameOrigin(r) {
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
	if session.Onetime {
		target = startPassword
	}
	http.Redirect(w, r, target, 303)
}

// accountFactor offers, enrolls and removes the second factor of the own
// account. Enrolling and removing end every session: the account then signs in
// again with what it has now.
func (b *browserUI) accountFactor(w http.ResponseWriter, r *http.Request, c state.VaultCaller, v browserView, factor bool, fail func(int, string)) {
	v.Accounts, v.HasFactor = true, factor
	if r.Method == "GET" {
		if r.URL.RawQuery != "" || r.URL.Path != factorPath {
			fail(400, "Ungültiger Verwaltungsaufruf.")
			return
		}
		if v.CSRF == "" || b.sessions.Check(r, c.Fingerprint, false) != nil {
			http.Redirect(w, r, "/admin/login", 303)
			return
		}
		if factor {
			http.Redirect(w, r, "/admin/users/password", 303)
			return
		}
		uri, err := b.store.BeginConsoleFactor(r.Context(), c.Fingerprint, time.Now())
		if err != nil {
			fail(409, "Einrichtung nicht möglich. Erneut anmelden.")
			return
		}
		b.factorForm(w, http.StatusOK, v, uri)
		return
	}
	if !b.accountForm(w, r, c, &v, fail, map[string][]string{factorPath: {"code", "password"}, factorOffPath: {"code"}}[r.URL.Path]...) {
		return
	}
	switch r.URL.Path {
	case factorLaterPath:
		http.SetCookie(w, &http.Cookie{Name: factorLater, Value: "1", Path: "/", MaxAge: 365 * 24 * 3600, Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode})
		http.Redirect(w, r, "/admin/overview", 303)
		return
	case factorOffPath:
		switch err := b.store.RemoveConsoleFactor(r.Context(), c.Fingerprint, r.PostForm.Get("code"), time.Now().UTC()); {
		case errors.Is(err, state.ErrConsoleLogin):
			fail(401, v.proofRefused())
			return
		case err != nil:
			fail(409, "Die Änderung wurde nicht gespeichert. Seite erneut öffnen.")
			return
		}
		v.Notice = "Zweiter Faktor entfernt. Bitte neu anmelden."
	default:
		uri, err := b.store.PendingConsoleFactor(r.Context(), c.Fingerprint)
		if err != nil {
			fail(409, "Einrichtung nicht möglich. Erneut anmelden.")
			return
		}
		switch err = b.store.ConfirmConsoleFactor(r.Context(), c.Fingerprint, r.PostForm.Get("code"), r.PostForm.Get("password"), time.Now().UTC()); {
		case errors.Is(err, state.ErrConsoleCode):
			v.Error = "Code ungültig. Neuen Code aus der App eingeben."
			b.factorForm(w, http.StatusUnauthorized, v, uri)
			return
		case errors.Is(err, state.ErrConsoleLogin):
			v.Error = v.proofRefused()
			b.factorForm(w, http.StatusUnauthorized, v, uri)
			return
		case err != nil:
			fail(409, "Einrichtung nicht möglich. Erneut anmelden.")
			return
		}
		v.Notice = "Zweiter Faktor eingerichtet. Bitte mit Passwort und Code neu anmelden."
	}
	b.endSession(w, r, c)
	v.CSRF, v.Accounts = "", false
	v.Title = "Verwaltung öffnen"
	v.Login, v.PasswordLogin, v.AccountLogin = true, true, true
	b.render(w, 200, v)
}

func (b *browserUI) factorForm(w http.ResponseWriter, status int, v browserView, uri string) {
	u, err := url.Parse(uri)
	code, codeErr := qrCode(uri)
	if err != nil || codeErr != nil {
		http.Error(w, v.Text("Ansicht nicht verfügbar"), http.StatusServiceUnavailable)
		return
	}
	v.Title = "Authenticator-App einrichten"
	v.Factor = &browserFactorView{Secret: u.Query().Get("secret"), Code: code}
	b.render(w, status, v)
}
