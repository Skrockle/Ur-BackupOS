package server

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"ur-backupos/internal/notify"
	"ur-backupos/internal/state"
)

const notifyPath = "/admin/system/notify"

type browserNotifyView struct {
	Ready, HasMail, HasHook, HasPassword bool
	Mail                                 notify.Mail
	Port, To, HookHost                   string
	MailState, HookState                 browserNotifyState
	Rules                                []browserNotifyRule
}

type browserNotifyState struct{ State, Text, Detail string }

type browserNotifyRule struct {
	Event, Label string
	Mail, Hook   bool
}

func notifyFields(path string) ([]string, bool) {
	fields := []string{"csrf", "host", "port", "security", "user", "password", "from", "to", "url"}
	for _, e := range notifyEvents {
		fields = append(fields, "mail-"+string(e.Event), "hook-"+string(e.Event))
	}
	return fields, strings.HasPrefix(path, notifyPath+"/")
}

func notifyFailure(f notify.Failure) string {
	switch f {
	case notify.FailedConnect:
		return "Der Server ist nicht erreichbar oder die Adresse ist nicht erlaubt."
	case notify.FailedTLS:
		return "Die verschlüsselte Verbindung kommt nicht zustande. Verschlüsselung und Zertifikat des Servers prüfen."
	case notify.FailedLogin:
		return "Der Server lehnt die Anmeldung ab."
	case notify.FailedAddress:
		return "Der Server lehnt Absender oder Empfänger ab."
	case notify.FailedMalformed:
		return "Die gespeicherten Zugangsdaten sind nicht lesbar. Bitte neu eingeben."
	}
	return "Der Server nimmt die Nachricht nicht an."
}

func (b *browserUI) notifyPage(w http.ResponseWriter, r *http.Request, c state.VaultCaller, v browserView, fail func(int, string)) {
	if !v.CanManage || b.recovery {
		fail(http.StatusForbidden, "Benachrichtigungen benötigen Administratorrechte.")
		return
	}
	step := strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, notifyPath), "/")
	if r.URL.RawQuery != "" || (step == "") != (r.Method == http.MethodGet) || step != "" && r.Method != http.MethodPost {
		fail(http.StatusMethodNotAllowed, "Diese Methode ist nicht verfügbar.")
		return
	}
	v.Title = "Benachrichtigungen"
	v.Section = "notify"
	view := &browserNotifyView{}
	v.Notify = view
	n := b.notify
	if n == nil {
		v.Notice = "Benachrichtigungen sind auf diesem System nicht eingerichtet."
		b.render(w, http.StatusOK, v)
		return
	}
	status := http.StatusOK
	var typed *notify.Mail
	failed := ""
	switch step {
	case "":
	case "mail":
		m := mailForm(r)
		if status, failed = b.notifySave(r, c, v, "notify-mail", func(s *notifySettings) error { return n.setMail(s, m, r.PostForm.Get("password"), v.Language) }); failed != "" {
			typed = &m
		}
	case "hook":
		status, failed = b.notifySave(r, c, v, "notify-hook", func(s *notifySettings) error { return n.setHook(s, r.PostForm.Get("url"), v.Language) })
	case "mail/remove":
		status, failed = b.notifySave(r, c, v, "notify-mail-removed", func(s *notifySettings) error { s.Mail = nil; return nil })
	case "hook/remove":
		status, failed = b.notifySave(r, c, v, "notify-hook-removed", func(s *notifySettings) error { s.Hook = nil; return nil })
	case "rules":
		status, failed = b.notifySave(r, c, v, "notify-rules", func(s *notifySettings) error {
			s.Off = nil
			for _, e := range notifyEvents {
				for _, channel := range []string{"mail", "hook"} {
					if r.PostForm.Get(channel+"-"+string(e.Event)) != "on" {
						s.Off = append(s.Off, notifyRule{e.Event, channel})
					}
				}
			}
			return nil
		})
	case "mail/test", "hook/test":
		status, failed = b.notifyTest(w, r, v, strings.TrimSuffix(step, "/test"))
		if failed == "" {
			v.Notice = "Testnachricht gesendet."
		}
	default:
		fail(http.StatusNotFound, "Diese Seite gibt es nicht.")
		return
	}
	v.Error = failed
	if failed == "" && v.Notice == "" && step != "" {
		v.Notice = "Gespeichert."
	}
	if step != "" {
		v.follow(notifyPath)
	}
	s, err := n.settings()
	if err != nil && v.Error == "" {
		v.Error = "Die gespeicherten Einstellungen sind nicht lesbar. Bitte neu eingeben."
	}
	view.show(v, s, n.state())
	if typed != nil {
		view.form(*typed)
	}
	b.render(w, status, v)
}

func (view *browserNotifyView) form(m notify.Mail) {
	view.Mail, view.To, view.Port = m, strings.Join(m.To, "\n"), ""
	if m.Port != 0 {
		view.Port = strconv.Itoa(m.Port)
	}
}

func (view *browserNotifyView) show(v browserView, s notifySettings, st notifyState) {
	view.Ready = true
	view.form(notify.Mail{Port: 587, Security: notify.StartTLS})
	if s.Mail != nil {
		view.HasMail, view.HasPassword = true, len(s.Mail.Password) != 0
		view.form(s.Mail.Mail)
		view.MailState = notifyChannelState(v, st.Channels["mail"])
	}
	if s.Hook != nil {
		view.HasHook, view.HookHost = true, s.Hook.Host
		view.HookState = notifyChannelState(v, st.Channels["hook"])
	}
	for _, e := range notifyEvents {
		view.Rules = append(view.Rules, browserNotifyRule{string(e.Event), v.Text(e.Label), s.on(e.Event, "mail"), s.on(e.Event, "hook")})
	}
}

func notifyChannelState(v browserView, ch *notifyChannel) browserNotifyState {
	switch {
	case ch != nil && ch.Failed > 0:
		return browserNotifyState{"failed", v.Text("Kommt nicht an"), v.Text(notifyFailure(ch.Error))}
	case ch != nil && !ch.OK.IsZero():
		return browserNotifyState{"done", v.Text("Letzte Meldung") + " " + v.Date(ch.OK), ""}
	}
	return browserNotifyState{"", v.Text("Noch keine Meldung gesendet"), ""}
}

func mailForm(r *http.Request) notify.Mail {
	f := func(name string) string { return strings.TrimSpace(r.PostForm.Get(name)) }
	port, _ := strconv.Atoi(f("port"))
	return notify.Mail{Host: f("host"), Port: port, Security: f("security"), User: f("user"), From: f("from"), To: strings.FieldsFunc(f("to"), func(r rune) bool { return r == '\n' || r == '\r' || r == ',' || r == ';' || r == ' ' })}
}

var (
	errNotifyMail     = errors.New("Die Angaben sind ungültig. Server, Port, Absender und Empfänger prüfen. Ohne Verschlüsselung ist keine Anmeldung möglich.")
	errNotifyPassword = errors.New("Bitte das Passwort eingeben. Es gilt nur für diesen Server und diesen Benutzer.")
	errNotifyHook     = errors.New("Die Adresse ist ungültig. Sie muss mit https:// beginnen.")
)

func (n *notifier) setMail(s *notifySettings, m notify.Mail, password, language string) error {
	if m.Check() != nil || len(password) > 512 {
		return errNotifyMail
	}
	next := &notifyMail{Mail: m, Language: language}
	switch {
	case m.User == "":
	case password != "":
		sealed, err := n.seal(mailUse(m), password)
		if err != nil {
			return err
		}
		next.Password = sealed
	case s.Mail != nil && len(s.Mail.Password) != 0 && mailUse(s.Mail.Mail) == mailUse(m):
		next.Password = s.Mail.Password
	default:
		return errNotifyPassword
	}
	s.Mail = next
	return nil
}

func (n *notifier) setHook(s *notifySettings, address, language string) error {
	address = strings.TrimSpace(address)
	host, err := notify.CheckHook(address)
	if err != nil {
		return errNotifyHook
	}
	sealed, err := n.seal(hookUse(host), address)
	if err != nil {
		return err
	}
	s.Hook = &notifyHook{Host: host, Language: language, URL: sealed}
	return nil
}

func (b *browserUI) notifySave(r *http.Request, c state.VaultCaller, v browserView, subject string, edit func(*notifySettings) error) (int, string) {
	// Check first: a mistyped form is no change.
	probe, _ := b.notify.settings()
	err := edit(&probe)
	if err == nil {
		if b.store.RequestSystemChange(r.Context(), c, state.SystemChange{Subject: subject}) != nil {
			return http.StatusServiceUnavailable, systemNotRecorded
		}
		err = b.notify.change(edit)
		_ = b.store.CompleteSystemChange(r.Context(), v.Principal.ID, state.SystemChange{Subject: subject}, err == nil, time.Now().UTC())
	}
	switch {
	case err == nil:
		return http.StatusOK, ""
	case errors.Is(err, errNotifyMail), errors.Is(err, errNotifyPassword), errors.Is(err, errNotifyHook):
		return http.StatusUnprocessableEntity, err.Error()
	}
	return http.StatusServiceUnavailable, "Die Einstellungen konnten nicht gespeichert werden."
}

func (b *browserUI) notifyTest(w http.ResponseWriter, r *http.Request, v browserView, channel string) (int, string) {
	n := b.notify
	if !n.testing.TryLock() {
		return http.StatusConflict, "Es wird schon eine Testnachricht gesendet."
	}
	defer n.testing.Unlock()
	s, err := n.settings()
	if err != nil || channel == "mail" && s.Mail == nil || channel == "hook" && s.Hook == nil {
		return http.StatusConflict, "Bitte zuerst speichern."
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(notifySend + 10*time.Second))
	msg := n.message(v, []notify.Event{{Kind: "test", Title: v.Text("Testnachricht")}})
	if err = n.send(r.Context(), s, channel, msg); err != nil {
		f := notify.FailedConnect
		errors.As(err, &f)
		return http.StatusBadGateway, notifyFailure(f)
	}
	return http.StatusOK, ""
}

// notifyPoint: messages that do not arrive are an open point themselves.
func (b *browserUI) notifyPoint(v browserView) []browserOpenPoint {
	if b.notify == nil || !v.CanManage || b.recovery {
		return nil
	}
	s, err := b.notify.settings()
	if err != nil {
		return []browserOpenPoint{{"failed", v.Text("Benachrichtigungen kommen nicht an"), v.Text("Die gespeicherten Einstellungen sind nicht lesbar. Bitte neu eingeben."), notifyPath}}
	}
	st := b.notify.state()
	for _, name := range []string{"mail", "hook"} {
		ch := st.Channels[name]
		if known := name == "mail" && s.Mail != nil || name == "hook" && s.Hook != nil; known && ch != nil && ch.Failed > 0 {
			return []browserOpenPoint{{"failed", v.Text("Benachrichtigungen kommen nicht an"), v.Text(notifyFailure(ch.Error)), notifyPath}}
		}
	}
	return nil
}
