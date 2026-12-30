package server

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"ur-backupos/internal/spool"
	"ur-backupos/internal/state"
	"ur-backupos/internal/strictjson"
)

// How a console account signs in and how long it stays: the step between
// password and second factor, the way back to the page somebody came from, and
// the time after which an unattended console signs out.

const (
	loginPath     = "/admin/login"
	loginCodePath = "/admin/login/code"
	sessionPath   = "/admin/users/session"

	loginStepCookie   = "__Host-urbackupos-login"
	loginStepLifetime = 5 * time.Minute
	loginStepTries    = 5
	maxLoginSteps     = 64

	sessionSettingsFile = "settings.json"
	sessionFormat       = 1
	defaultIdle         = 30 // minutes
	maxIdle             = 24 * 60
)

// loginStep is a right password that still lacks its code. It opens nothing.
type loginStep struct {
	user, credential, next string
	until                  time.Time
	failed                 int
}

type loginSteps struct {
	mu    sync.Mutex
	steps map[[sha256.Size]byte]loginStep
}

func (l *loginSteps) begin(w http.ResponseWriter, s loginStep, now time.Time) {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	value := base64.RawURLEncoding.EncodeToString(b)
	s.until = now.Add(loginStepLifetime)
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.steps == nil {
		l.steps = map[[sha256.Size]byte]loginStep{}
	}
	var oldest [sha256.Size]byte
	for id, other := range l.steps {
		if !now.Before(other.until) {
			delete(l.steps, id)
		} else if old, ok := l.steps[oldest]; !ok || other.until.Before(old.until) {
			oldest = id
		}
	}
	if len(l.steps) >= maxLoginSteps {
		delete(l.steps, oldest)
	}
	l.steps[sha256.Sum256([]byte(value))] = s
	http.SetCookie(w, &http.Cookie{Name: loginStepCookie, Value: value, Path: "/", MaxAge: int(loginStepLifetime / time.Second), Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode})
}

func loginStepID(r *http.Request) (id [sha256.Size]byte, ok bool) {
	cookies := r.CookiesNamed(loginStepCookie)
	if len(cookies) != 1 {
		return id, false
	}
	return sha256.Sum256([]byte(cookies[0].Value)), true
}

func (l *loginSteps) look(r *http.Request, now time.Time) (loginStep, bool) {
	id, ok := loginStepID(r)
	if !ok {
		return loginStep{}, false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	s, ok := l.steps[id]
	return s, ok && now.Before(s.until)
}

// take removes the step while its code is checked, so one step never opens
// two sessions.
func (l *loginSteps) take(r *http.Request, now time.Time) (loginStep, bool) {
	s, ok := l.look(r, now)
	if !ok {
		return s, false
	}
	id, _ := loginStepID(r)
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok = l.steps[id]; ok {
		delete(l.steps, id)
	}
	return s, ok
}

// failed puts the step back for another code, unless there were too many.
func (l *loginSteps) failed(r *http.Request, s loginStep) bool {
	id, ok := loginStepID(r)
	if s.failed++; !ok || s.failed >= loginStepTries {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.steps[id] = s
	return true
}

// ownPage keeps only an address of a page of this console, as it may come from
// the address bar.
func ownPage(target string) string {
	u, err := url.Parse(target)
	if err != nil || len(target) > 200 || u.Scheme != "" || u.Host != "" || u.User != nil || u.Fragment != "" || u.RawPath != "" ||
		!strings.HasPrefix(target, "/admin/") || path.Clean(u.Path) != u.Path || strings.ContainsAny(target, "\\\r\n\t") ||
		u.Path == loginPath || u.Path == loginCodePath || u.Path == "/admin/logout" {
		return ""
	}
	return target
}

// toLogin sends the browser to the sign-in and remembers a page it was reading.
func toLogin(w http.ResponseWriter, r *http.Request) {
	target := loginPath
	if next := ownPage(r.URL.RequestURI()); next != "" && next != "/admin/overview" && r.Method == http.MethodGet {
		if q := "next=" + url.QueryEscape(next); len(q) <= 256 {
			target += "?" + q
		}
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

func (b *browserUI) loginForm(w http.ResponseWriter, status int, v browserView) {
	v.Title = "Verwaltung öffnen"
	v.Login, v.PasswordLogin, v.AccountLogin = true, true, true
	b.render(w, status, v)
}

func (b *browserUI) accountLogin(w http.ResponseWriter, r *http.Request, v browserView, fail func(int, string)) {
	v.Title = "Verwaltung öffnen"
	v.Login, v.PasswordLogin, v.AccountLogin = true, true, true
	v.ForgotOffer = b.forgotOffered(r)
	now := time.Now()
	if r.Method == http.MethodGet {
		if r.URL.RawQuery != "" {
			q, err := url.ParseQuery(r.URL.RawQuery)
			if err != nil || len(q) != 1 || len(q["next"]) != 1 {
				fail(400, "Anmeldeparameter sind nicht erlaubt.")
				return
			}
			v.LoginNext = ownPage(q.Get("next"))
		}
		// Signing out removes the cookie; one that opens nothing any more is
		// from a session that ended by itself.
		if len(r.CookiesNamed(csrfCookieName)) != 0 {
			if _, open := b.sessions.SessionCredential(r); !open {
				v.LoginEnded = true
			}
		}
		b.loginForm(w, 200, v)
		return
	}
	if !browserForm(w, r, "username", "password", "next") {
		fail(400, "Ungültiges Anmeldeformular.")
		return
	}
	// Login has no session token yet: a foreign page must not be able to
	// spend the account's failure budget, so the origin must be our own.
	if !b.sessions.SameOrigin(r) {
		fail(403, "Formularschutz ungültig. Seite neu öffnen.")
		return
	}
	v.LoginNext = ownPage(r.PostForm.Get("next"))
	user := r.PostForm.Get("username")
	session, err := b.store.ConsoleLogin(r.Context(), user, r.PostForm.Get("password"), "", now)
	if errors.Is(err, state.ErrConsoleCodeNeeded) {
		b.logins.begin(w, loginStep{user: user, credential: session.Credential, next: v.LoginNext}, now)
		http.Redirect(w, r, loginCodePath, 303)
		return
	}
	if err != nil {
		// One message for unknown account, wrong password and lockout: the
		// response must not tell which one it was.
		fail(401, loginRefused)
		return
	}
	b.openAccount(w, r, session, v.LoginNext, fail)
}

const loginRefused = "Anmeldung abgelehnt. Angaben prüfen oder nach mehreren Fehlversuchen fünf Minuten warten."

// accountCode is the second step: only who gave the right password in this
// browser sees it.
func (b *browserUI) accountCode(w http.ResponseWriter, r *http.Request, v browserView, fail func(int, string)) {
	now := time.Now()
	form := func(status int, message string) {
		v.Title = "Code eingeben"
		v.Error = message
		v.Login, v.LoginCode = true, true
		b.render(w, status, v)
	}
	if r.Method == http.MethodGet {
		if _, ok := b.logins.look(r, now); !ok || r.URL.RawQuery != "" {
			http.Redirect(w, r, loginPath, 303)
			return
		}
		form(200, "")
		return
	}
	if !browserForm(w, r, "code") {
		fail(400, "Ungültiges Anmeldeformular.")
		return
	}
	if !b.sessions.SameOrigin(r) {
		fail(403, "Formularschutz ungültig. Seite neu öffnen.")
		return
	}
	step, ok := b.logins.take(r, now)
	if !ok {
		http.Redirect(w, r, loginPath, 303)
		return
	}
	session, err := b.store.ConsoleLoginCode(r.Context(), step.user, step.credential, strings.TrimSpace(r.PostForm.Get("code")), now)
	if err != nil {
		if b.logins.failed(r, step) {
			form(401, "Code abgelehnt. Neuen Code aus der App eingeben oder nach mehreren Fehlversuchen fünf Minuten warten.")
			return
		}
		v.LoginNext, v.Error = step.next, loginRefused
		b.loginForm(w, 401, v)
		return
	}
	b.openAccount(w, r, session, step.next, fail)
}

func (b *browserUI) openAccount(w http.ResponseWriter, r *http.Request, session state.ConsoleSession, next string, fail func(int, string)) {
	c := state.VaultCaller{Principal: session.Principal, Fingerprint: session.Credential}
	if status, message := b.openSession(w, r, c); status != 0 {
		fail(status, message)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: loginStepCookie, Path: "/", MaxAge: -1, Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode})
	target := "/admin/overview"
	switch {
	case session.Onetime:
		target = startPassword
	case next != "":
		target = next
	}
	http.Redirect(w, r, target, 303)
}

// sessionLimit is the setting for all console accounts. Minutes 0 is off.
type sessionLimit struct {
	mu   sync.Mutex
	file string
}

type sessionSettings struct {
	Format  int       `json:"format"`
	Minutes int       `json:"minutes"`
	Changed time.Time `json:"changed"`
}

func newSessionLimit(dir string) (*sessionLimit, error) {
	invalid := errors.New("invalid session directory")
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir {
		return nil, invalid
	}
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, invalid
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0o077 != 0 {
		return nil, invalid
	}
	return &sessionLimit{file: filepath.Join(dir, sessionSettingsFile)}, nil
}

// minutes falls back to the default: an unreadable setting must neither lock
// anybody out nor leave the console open.
func (l *sessionLimit) minutes() int {
	if l == nil {
		return defaultIdle
	}
	data, err := spool.Read(l.file, 4<<10)
	s := sessionSettings{}
	if err != nil || strictjson.Decode(data, &s) != nil || s.Format != sessionFormat || s.Minutes < 0 || s.Minutes > maxIdle {
		return defaultIdle
	}
	return s.Minutes
}

type browserSessionView struct {
	Choices []int
	Minutes int
	Own     bool
	Input   string
}

func newBrowserSessionView(minutes int) *browserSessionView {
	s := &browserSessionView{Choices: []int{5, 15, 30, 60}, Minutes: minutes, Own: minutes != 0}
	for _, m := range s.Choices {
		if m == minutes {
			s.Own = false
		}
	}
	if s.Own {
		s.Input = strconv.Itoa(minutes)
	}
	return s
}

// changeSessionLimit reads the form and applies it at once, also to the
// sessions that are open. It reports the message to show, or none.
func (b *browserUI) changeSessionLimit(r *http.Request, c state.VaultCaller, view *browserUsersView) (int, string) {
	given := r.PostForm.Get("minutes")
	if given == "own" {
		given = strings.TrimSpace(r.PostForm.Get("own"))
		view.Session = &browserSessionView{Choices: view.Session.Choices, Own: true, Input: given}
		if given == "0" {
			given = ""
		}
	}
	minutes, err := strconv.Atoi(given)
	if err != nil || minutes < 0 || minutes > maxIdle {
		return http.StatusUnprocessableEntity, "Eine ganze Zahl von 1 bis 1440 Minuten eingeben."
	}
	b.limit.mu.Lock()
	defer b.limit.mu.Unlock()
	change := state.SystemChange{Subject: "session-limit", Detail: "minutes-" + strconv.Itoa(minutes)}
	if b.store.RequestSystemChange(r.Context(), c, change) != nil {
		return http.StatusServiceUnavailable, systemNotRecorded
	}
	err = spool.Write(b.limit.file, sessionSettings{sessionFormat, minutes, time.Now().UTC()}, 0o600)
	_ = b.store.CompleteSystemChange(r.Context(), c.Principal.ID, change, err == nil, time.Now())
	if err != nil {
		return http.StatusServiceUnavailable, "Die Änderung wurde nicht gespeichert. Seite erneut öffnen."
	}
	b.sessions.SetAccountIdle(time.Duration(minutes) * time.Minute)
	return 0, ""
}
