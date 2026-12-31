package server

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/hostsetup"
	"ur-backupos/internal/identifiers"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/secrets"
	"ur-backupos/internal/spool"
	"ur-backupos/internal/state"
)

// The first start in the browser (docs/architecture/2026-12-20-appliance-first-start.md):
// the first administrator, then the recovery key, then the offer of a second
// factor. Nothing else opens before the first two are done.
const (
	setupPath       = "/admin/setup"
	setupKeyPath    = "/admin/setup/key"
	setupKeyFile    = "/admin/setup/key/file"
	setupKeyDone    = "/admin/setup/key/done"
	startPassword   = "/admin/password"
	factorPath      = "/admin/factor"
	factorLaterPath = "/admin/factor/later"
	factorOffPath   = "/admin/factor/remove"
	factorLater     = "__Host-urbackupos-factor-later"
)

type browserSetupView struct {
	Admin, Start, Closed, Key bool
	User                      string
	At                        string // the first account
	Recovery                  string // the key itself, only on its own page
	Lost                      bool   // restarted before it was written down
}

// browserProof is the one field that critical steps ask for.
type browserProof struct {
	browserView
	Field string
}

func (v browserView) Proof(id string) browserProof { return browserProof{v, id} }

// recoveryKeyOffer holds the paper key of the appliance until its owner has
// written it down. The key exists only in memory; the marker outlasts a
// restart and makes the next start create a new key.
type recoveryKeyOffer struct {
	file, marker string
	done         atomic.Bool
}

func newRecoveryKeyOffer(file, marker string) (*recoveryKeyOffer, error) {
	if file == "" && marker == "" {
		return nil, nil
	}
	if !filepath.IsAbs(file) || !filepath.IsAbs(marker) {
		return nil, errors.New("recovery key file and marker belong together")
	}
	return &recoveryKeyOffer{file: file, marker: marker}, nil
}

// waiting fails closed: only a marker that is certainly gone ends the setup.
func (o *recoveryKeyOffer) waiting() bool {
	if o == nil || o.done.Load() {
		return false
	}
	_, err := os.Lstat(o.marker)
	if errors.Is(err, os.ErrNotExist) {
		o.done.Store(true)
		return false
	}
	return true
}

func (o *recoveryKeyOffer) read() string {
	data, err := privatefs.ReadPrivate(o.file, 256)
	key := strings.TrimSpace(string(data))
	clear(data)
	if err != nil {
		return ""
	}
	if _, err = secrets.RecipientOf(key); err != nil {
		return ""
	}
	return key
}

// confirm removes the key first: without the marker nothing would.
func (o *recoveryKeyOffer) confirm() error {
	if err := os.Remove(o.file); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Remove(o.marker); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return privatefs.SyncDirectory(filepath.Dir(o.marker))
}

// localPeer: the setup without a password answers only the own network.
func localPeer(remote string, networks func() ([]net.Addr, error)) bool {
	peer, err := netip.ParseAddrPort(remote)
	if err != nil {
		return false
	}
	ip := peer.Addr().Unmap().WithZone("")
	if ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
		return true
	}
	own, err := networks()
	if err != nil {
		return false
	}
	for _, a := range own {
		if p, err := netip.ParsePrefix(a.String()); err == nil && p.Bits() > 0 && p.Contains(ip) {
			return true
		}
	}
	return false
}

// setupOpen asks the store until the setup is over; it never opens again.
func (b *browserUI) setupOpen(r *http.Request) (bool, error) {
	if b.recovery || b.setupOver.Load() {
		return false, nil
	}
	open, _, err := b.store.Setup(r.Context())
	if err == nil && !open {
		b.setupOver.Store(true)
	}
	return open, err
}

func (b *browserUI) setupAdmin(w http.ResponseWriter, r *http.Request, v browserView, open bool, fail func(int, string)) {
	v.Title = "Ur-BackupOS einrichten"
	view := &browserSetupView{Admin: true, User: "admin"}
	v.First = view
	closed := func(status int) {
		_, at, err := b.store.Setup(r.Context())
		if err != nil || at.IsZero() {
			fail(503, "Zustand konnte nicht geladen werden. Seite erneut öffnen.")
			return
		}
		v.Zone = b.zone()
		v.Title, v.First = "Bereits eingerichtet", &browserSetupView{Closed: true, At: v.Date(at)}
		b.render(w, status, v)
	}
	if !open {
		if r.Method == http.MethodGet {
			closed(http.StatusOK)
		} else {
			closed(http.StatusConflict)
		}
		return
	}
	if !localPeer(r.RemoteAddr, net.InterfaceAddrs) {
		v.First = nil
		fail(403, "Die Einrichtung ist nur aus dem eigenen Netz erreichbar.")
		return
	}
	if r.Method == http.MethodGet {
		b.render(w, 200, v)
		return
	}
	if !browserForm(w, r, "username", "password", "password2", "zone") {
		fail(400, "Ungültiges Verwaltungsformular.")
		return
	}
	// There is no session yet, so no token either: the origin must be our own.
	if !b.sessions.SameOrigin(r) {
		fail(403, "Formularschutz ungültig. Seite neu öffnen.")
		return
	}
	id, password := strings.TrimSpace(r.PostForm.Get("username")), r.PostForm.Get("password")
	view.User = id
	refuse := func(message string) {
		v.Error = message
		b.render(w, http.StatusUnprocessableEntity, v)
	}
	switch {
	case !identifiers.Valid(id) || id == "local-admin":
		refuse("Der Name besteht aus Kleinbuchstaben, Ziffern, Bindestrich oder Unterstrich und hat höchstens 64 Zeichen.")
		return
	case password != r.PostForm.Get("password2"):
		refuse("Die neuen Passwörter stimmen nicht überein.")
		return
	}
	switch err := b.store.CompleteSetup(r.Context(), id, password, time.Now().UTC()); {
	case err == nil:
		b.setupOver.Store(true)
	case errors.Is(err, state.ErrSetupClosed):
		closed(http.StatusConflict)
		return
	case errors.Is(err, state.ErrConsolePassword):
		refuse("Das Passwort braucht 12 bis 256 Zeichen.")
		return
	default:
		fail(503, "Die Änderung wurde nicht gespeichert. Seite erneut öffnen.")
		return
	}
	b.signIn(w, r, id, password, r.PostForm.Get("zone"), fail)
}

// adoptZone sets the time zone of the first administrator's browser on a fresh
// device. It never replaces a setting, and a zone the system does not know or
// a failure leaves UTC: the overview then asks for it.
func (b *browserUI) adoptZone(ctx context.Context, c state.VaultCaller, zone string) {
	if b.hostSetup == nil || zone == "" {
		return
	}
	st, ok := b.hostSetup.readStatus()
	if !ok || st.State != "default" || st.Setup.Zone == zone || !slices.Contains(zoneNames("UTC"), zone) {
		return
	}
	st.Setup.Zone = zone
	setup, err := hostsetup.Normalize(st.Setup)
	if err != nil || b.store.RequestSystemChange(ctx, c, state.SystemChange{Subject: "host-apply"}) != nil {
		return
	}
	_ = spool.Write(filepath.Join(b.hostSetup.dir, "request.json"), hostRequest{c.Principal.ID, setup}, 0o600)
}

// signIn opens the session after the own password was just set.
func (b *browserUI) signIn(w http.ResponseWriter, r *http.Request, id, password, zone string, fail func(int, string)) {
	session, err := b.store.ConsoleLogin(r.Context(), id, password, "", time.Now())
	if err != nil {
		http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
		return
	}
	caller := state.VaultCaller{Principal: session.Principal, Fingerprint: session.Credential}
	if status, message := b.openSession(w, r, caller); status != 0 {
		fail(status, message)
		return
	}
	b.adoptZone(r.Context(), caller, zone)
	http.Redirect(w, r, "/admin/overview", http.StatusSeeOther)
}

// accountForm checks a form of a signed-in account outside serveMode.
func (b *browserUI) accountForm(w http.ResponseWriter, r *http.Request, c state.VaultCaller, v *browserView, fail func(int, string), fields ...string) bool {
	if b.updates.trial() {
		fail(409, trialLocked)
		return false
	}
	if !browserForm(w, r, append(fields, "csrf")...) {
		fail(400, "Ungültiges Verwaltungsformular.")
		return false
	}
	submitted := r.PostForm.Get("csrf")
	if v.CSRF == "" || submitted != v.CSRF {
		fail(403, "Formularschutz ungültig. Seite neu öffnen.")
		return false
	}
	r.Header.Set("X-CSRF-Token", submitted)
	if b.sessions.Check(r, c.Fingerprint, true) != nil {
		fail(403, "Sitzung oder Formularschutz ungültig. Erneut anmelden.")
		return false
	}
	return true
}

func (b *browserUI) setupKey(w http.ResponseWriter, r *http.Request, c state.VaultCaller, v browserView, fail func(int, string)) {
	if c.Principal.Role != access.Administrator {
		fail(403, "Die Einrichtung ist noch nicht abgeschlossen.")
		return
	}
	if r.Method == http.MethodGet {
		if r.URL.RawQuery != "" || r.URL.Path == setupKeyDone {
			fail(400, "Ungültiger Verwaltungsaufruf.")
			return
		}
		if v.CSRF == "" || b.sessions.Check(r, c.Fingerprint, false) != nil {
			http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
			return
		}
		key := b.recoveryKey.read()
		if r.URL.Path == setupKeyFile && key != "" {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.Header().Set("Content-Disposition", `attachment; filename="ur-backupos-recovery-key.txt"`)
			_, _ = w.Write([]byte("Ur-BackupOS https://" + b.host + "\r\n" + v.Text("Wiederherstellungsschlüssel") + "\r\n" + key + "\r\n"))
			return
		}
		v.Title = "Schlüssel aufbewahren"
		v.First = &browserSetupView{Key: true, Recovery: key, Lost: key == ""}
		b.render(w, http.StatusOK, v)
		return
	}
	if r.URL.Path != setupKeyDone {
		fail(405, "Diese Methode ist nicht verfügbar.")
		return
	}
	if !b.accountForm(w, r, c, &v, fail, "noted") {
		return
	}
	key := b.recoveryKey.read()
	if key == "" || r.PostForm.Get("noted") != "yes" {
		v.Title = "Schlüssel aufbewahren"
		v.First = &browserSetupView{Key: true, Recovery: key, Lost: key == ""}
		if key != "" {
			v.Error = "Zuerst bestätigen, dass der Schlüssel aufbewahrt ist."
		}
		b.render(w, http.StatusUnprocessableEntity, v)
		return
	}
	change := state.SystemChange{Subject: "recovery-key"}
	if b.store.RequestSystemChange(r.Context(), c, change) != nil {
		fail(503, systemNotRecorded)
		return
	}
	err := b.recoveryKey.confirm()
	_ = b.store.CompleteSystemChange(r.Context(), c.Principal.ID, change, err == nil, time.Now())
	if err != nil {
		fail(503, "Die Änderung wurde nicht gespeichert. Seite erneut öffnen.")
		return
	}
	http.Redirect(w, r, "/admin/overview", http.StatusSeeOther)
}

// ownStartPassword replaces a password that somebody else set.
func (b *browserUI) ownStartPassword(w http.ResponseWriter, r *http.Request, c state.VaultCaller, v browserView, fail func(int, string)) {
	v.Title = "Eigenes Passwort festlegen"
	v.First = &browserSetupView{Start: true, User: c.Principal.ID}
	if r.Method == http.MethodGet {
		if r.URL.RawQuery != "" {
			fail(400, "Ungültiger Verwaltungsaufruf.")
			return
		}
		if v.CSRF == "" || b.sessions.Check(r, c.Fingerprint, false) != nil {
			http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
			return
		}
		b.render(w, http.StatusOK, v)
		return
	}
	if !b.accountForm(w, r, c, &v, fail, "password", "password2") {
		return
	}
	password := r.PostForm.Get("password")
	if password != r.PostForm.Get("password2") {
		v.Error = "Die neuen Passwörter stimmen nicht überein."
		b.render(w, http.StatusUnprocessableEntity, v)
		return
	}
	switch err := b.store.ReplaceOnetimePassword(r.Context(), c.Fingerprint, password, time.Now().UTC()); {
	case err == nil:
	case errors.Is(err, state.ErrConsolePassword):
		v.Error = "Neues Passwort ungültig: 12 bis 256 Zeichen und anders als das bisherige."
		b.render(w, http.StatusUnprocessableEntity, v)
		return
	default:
		fail(503, "Die Änderung wurde nicht gespeichert. Seite erneut öffnen.")
		return
	}
	b.endSession(w, r, c)
	b.signIn(w, r, c.Principal.ID, password, "", fail)
}

func (b *browserUI) endSession(w http.ResponseWriter, r *http.Request, c state.VaultCaller) {
	if cookie, err := b.sessions.End(r, c.Fingerprint); err == nil {
		http.SetCookie(w, &cookie)
		cookie.Name = csrfCookieName
		http.SetCookie(w, &cookie)
	}
}

// confirmProof is the one check before every critical step: a console account
// repeats its app code or, without a second factor, its password; a client
// certificate is a second factor itself. Any other way in proves nothing.
func (b *browserUI) confirmProof(r *http.Request, c state.VaultCaller, v browserView, now time.Time) (int, string) {
	if v.Accounts {
		if b.store.ConfirmConsoleProof(r.Context(), c.Fingerprint, r.PostForm.Get("code"), now) != nil {
			return http.StatusUnauthorized, v.proofRefused()
		}
		return http.StatusOK, ""
	}
	if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 {
		return http.StatusUnauthorized, v.proofRefused()
	}
	return http.StatusOK, ""
}

func (v browserView) proofRefused() string {
	if v.Accounts && !v.HasFactor {
		return "Das Passwort stimmt nicht. Nach mehreren Fehlversuchen fünf Minuten warten."
	}
	return "Der Code stimmt nicht oder wurde schon benutzt. Den nächsten Code aus der App eingeben."
}

// factorHint: signed in without a second factor and not put aside yet.
func (b *browserUI) factorHint(r *http.Request, v browserView) bool {
	if !v.Accounts || v.HasFactor {
		return false
	}
	_, err := r.Cookie(factorLater)
	return err != nil
}
