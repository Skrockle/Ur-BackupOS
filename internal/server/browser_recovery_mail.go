package server

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"ur-backupos/internal/notify"
	"ur-backupos/internal/state"
)

// A forgotten password (docs/architecture/2026-12-28-recovery-mail.md). It uses
// the mail server of the notifications and answers only the own network.
const (
	forgotPath      = "/admin/forgot"
	forgotNewPath   = "/admin/forgot/new"
	ownMailPath     = "/admin/users/mail"
	ownMailConfirm  = "/admin/users/mail/confirm"
	ownMailRemove   = "/admin/users/mail/remove"
	recoverySending = 4 // codes on their way at the same time
)

type browserForgotView struct {
	Code bool // the second step
	User string
}

type browserOwnMailView struct {
	Ready            bool // a mail server is set up
	Address, Pending string
	Typed            string
}

// mailReady says whether the notifications have a mail server.
func (b *browserUI) mailReady() bool {
	if b.notify == nil || b.recovery {
		return false
	}
	s, err := b.notify.settings()
	return err == nil && s.Mail != nil
}

// sendCode mails one code. The message carries no link: whoever gets used to
// clicking one here would click a foreign one as well.
func (n *notifier) sendCode(ctx context.Context, v browserView, to, title, code string) error {
	s, err := n.settings()
	if err != nil || s.Mail == nil {
		return notify.FailedMalformed
	}
	mail := *s.Mail
	mail.To = []string{to}
	s.Mail = &mail
	device, err := os.Hostname()
	if err != nil {
		device = "ur-backupos"
	}
	return n.send(ctx, s, "mail", notify.Message{Device: device, At: n.now(), Subject: device + ": " + v.Text(title), Text: v.Text(title) + "\n\n" + code[:4] + " " + code[4:] + "\n\n" + v.Text("Der Code gilt 15 Minuten.") + "\n" + v.Text("Nicht angefordert? Dann ist nichts zu tun, es ändert sich nichts.") + "\n"})
}

func (b *browserUI) forgotOffered(r *http.Request) bool {
	return b.mailReady() && localPeer(r.RemoteAddr, net.InterfaceAddrs)
}

// forgot is open without a session. It never tells whether an account or an
// address exists.
func (b *browserUI) forgot(w http.ResponseWriter, r *http.Request, v browserView, fail func(int, string)) {
	v.Title = "Passwort zurücksetzen"
	switch {
	case !b.mailReady():
		fail(http.StatusNotFound, "Diese Seite gibt es nicht.")
		return
	case !localPeer(r.RemoteAddr, net.InterfaceAddrs):
		fail(http.StatusForbidden, "Das Zurücksetzen ist nur aus dem eigenen Netz erreichbar.")
		return
	case r.URL.RawQuery != "" || r.Method == http.MethodGet && r.URL.Path != forgotPath:
		fail(http.StatusBadRequest, "Ungültiger Verwaltungsaufruf.")
		return
	case b.updates.trial():
		fail(http.StatusConflict, trialLocked)
		return
	}
	view := &browserForgotView{}
	v.Forgot = view
	if r.Method == http.MethodGet {
		b.render(w, http.StatusOK, v)
		return
	}
	fields := []string{"username"}
	if r.URL.Path == forgotNewPath {
		fields = []string{"username", "mail", "code", "password", "password2"}
	}
	if !browserForm(w, r, fields...) {
		fail(http.StatusBadRequest, "Ungültiges Verwaltungsformular.")
		return
	}
	// There is no session, so no token either: the origin must be our own.
	if !b.sessions.SameOrigin(r) {
		fail(http.StatusForbidden, "Formularschutz ungültig. Seite neu öffnen.")
		return
	}
	id := strings.TrimSpace(r.PostForm.Get("username"))
	view.Code, view.User = true, id
	if r.URL.Path == forgotPath {
		if b.requestCode(r, v, id) != nil {
			fail(http.StatusServiceUnavailable, "Zustand konnte nicht geladen werden. Seite erneut öffnen.")
			return
		}
		b.render(w, http.StatusOK, v)
		return
	}
	refuse := func(status int, message string) {
		v.Error = message
		b.render(w, status, v)
	}
	password := r.PostForm.Get("password")
	if password != r.PostForm.Get("password2") {
		refuse(http.StatusUnprocessableEntity, "Die neuen Passwörter stimmen nicht überein.")
		return
	}
	switch err := b.store.RecoverPassword(r.Context(), id, r.PostForm.Get("mail"), r.PostForm.Get("code"), password, time.Now().UTC()); {
	case err == nil:
	case errors.Is(err, state.ErrConsolePassword):
		refuse(http.StatusUnprocessableEntity, "Das Passwort braucht 12 bis 256 Zeichen.")
		return
	case errors.Is(err, state.ErrConsoleLogin):
		refuse(http.StatusUnauthorized, "Code ungültig oder abgelaufen. Nach fünf Fehlversuchen einen neuen anfordern.")
		return
	default:
		refuse(http.StatusServiceUnavailable, "Die Änderung wurde nicht gespeichert. Seite erneut öffnen.")
		return
	}
	v.Forgot = nil
	v.Title, v.Notice = "Verwaltung öffnen", "Passwort geändert. Bitte neu anmelden."
	v.Login, v.PasswordLogin, v.AccountLogin = true, true, true
	b.render(w, http.StatusOK, v)
}

// requestCode sends in the background: how long the answer takes must not tell
// whether there was something to send.
func (b *browserUI) requestCode(r *http.Request, v browserView, id string) error {
	select {
	case b.codes <- struct{}{}:
	default:
		return nil
	}
	address, code, err := b.store.RequestPasswordCode(r.Context(), id, time.Now().UTC())
	if err != nil || address == "" {
		<-b.codes
		return err
	}
	ctx := context.WithoutCancel(r.Context())
	go func() {
		defer func() { <-b.codes }()
		_ = b.notify.sendCode(ctx, v, address, "Code zum Zurücksetzen des Passworts", code)
	}()
	return nil
}

func (b *browserUI) ownMailView(r *http.Request, c state.VaultCaller) *browserOwnMailView {
	view := &browserOwnMailView{Ready: b.mailReady()}
	view.Address, view.Pending, _ = b.store.RecoveryAddress(r.Context(), c.Fingerprint, time.Now().UTC())
	return view
}

// ownMail changes the address of the own account.
func (b *browserUI) ownMail(w http.ResponseWriter, r *http.Request, c state.VaultCaller, v browserView, fail func(int, string)) {
	v.Title = "Mein Konto"
	v.Users.Own = true
	if r.Method != http.MethodPost {
		fail(http.StatusMethodNotAllowed, "Diese Methode ist nicht verfügbar.")
		return
	}
	now, status, typed := time.Now().UTC(), http.StatusOK, ""
	refuse := func(code int, message string) { status, v.Error = code, message }
	var err error
	switch r.URL.Path {
	case ownMailPath:
		typed = strings.TrimSpace(r.PostForm.Get("address"))
		if !b.mailReady() {
			refuse(http.StatusConflict, "Zuerst unter Benachrichtigungen einen Mailserver eintragen.")
			break
		}
		if !notify.ValidAddress(typed) {
			refuse(http.StatusUnprocessableEntity, "Die Mailadresse ist ungültig.")
			break
		}
		var code string
		if code, err = b.store.BeginRecoveryAddress(r.Context(), c.Fingerprint, r.PostForm.Get("code"), typed, now); err != nil {
			break
		}
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(notifySend + 10*time.Second))
		if sent := b.notify.sendCode(r.Context(), v, typed, "Code zum Bestätigen der Mailadresse", code); sent != nil {
			f := notify.FailedConnect
			errors.As(sent, &f)
			refuse(http.StatusBadGateway, notifyFailure(f))
			break
		}
		v.Notice = "Code gesendet."
	case ownMailConfirm:
		if err = b.store.ConfirmRecoveryAddress(r.Context(), c.Fingerprint, r.PostForm.Get("mail"), now); err == nil {
			v.Notice = "Mailadresse bestätigt."
		}
	case ownMailRemove:
		if err = b.store.RemoveRecoveryAddress(r.Context(), c.Fingerprint, r.PostForm.Get("code"), now); err == nil {
			v.Notice = "Mailadresse entfernt."
		}
	}
	switch {
	case err == nil:
	case errors.Is(err, state.ErrConsoleLogin):
		refuse(http.StatusUnauthorized, v.proofRefused())
	case errors.Is(err, state.ErrConsoleCode):
		refuse(http.StatusUnauthorized, "Code ungültig oder abgelaufen. Nach fünf Fehlversuchen einen neuen anfordern.")
	case errors.Is(err, state.ErrRecoveryBusy):
		refuse(http.StatusTooManyRequests, "In einer Stunde gehen höchstens drei Codes hinaus. Später erneut versuchen.")
	default:
		refuse(http.StatusServiceUnavailable, "Die Änderung wurde nicht gespeichert. Seite erneut öffnen.")
	}
	v.Users.Mail = b.ownMailView(r, c)
	if v.Error != "" {
		v.Users.Mail.Typed = typed
	}
	b.render(w, status, v)
}
