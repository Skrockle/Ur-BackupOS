package server

import (
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/notify"
	"ur-backupos/internal/notify/notifytest"
)

func TestForgottenPasswordByMail(t *testing.T) {
	smtp := (&notifytest.SMTP{Auth: "PLAIN", User: "box", Pass: "sehr-geheim"}).Start(t)
	f, origin, secret := accountFixture(t)
	n := testNotifier(t, f.server.browser, smtp.Roots)
	f.server.browser.notify = n
	chef := newAccountBrowser(t, f, origin)
	waitFor(t, "the console", func() bool {
		r, err := chef.client.Get(origin + "/admin/login")
		if err == nil {
			r.Body.Close()
		}
		return err == nil
	})
	expect := func(a *accountBrowser, method, path string, form url.Values, want int, text string) string {
		t.Helper()
		code, body := a.do(method, path, form)
		if code != want || !strings.Contains(body, text) {
			t.Fatal(method, path, code, text, body)
		}
		return body
	}
	digits := regexp.MustCompile(`(?m)^(\d{4}) (\d{4})$`)
	mail := func(count int, to string) string {
		t.Helper()
		waitFor(t, "the mail", func() bool { return len(smtp.Messages()) == count })
		message := smtp.Messages()[count-1]
		m := digits.FindStringSubmatch(notifytest.Body(message))
		if m == nil || !strings.Contains(message, "To: "+to+"\n") || strings.Contains(notifytest.Body(message), "http") {
			t.Fatal(message)
		}
		return m[1] + m[2]
	}
	// Each step may use the code of a different half minute.
	awaitPeriod()
	step := time.Now().Add(-30 * time.Second)
	app := func() string {
		step = step.Add(30 * time.Second)
		return totpCode(t, secret, step.Add(-30*time.Second))
	}

	// Without a mail server nothing is offered.
	if strings.Contains(expect(chef, "GET", "/admin/login", nil, 200, ""), forgotPath) {
		t.Fatal("offered without a mail server")
	}
	expect(chef, "GET", forgotPath, nil, 404, "")
	expect(chef, "POST", "/admin/login", url.Values{"username": {"chef"}, "password": {"ein eigenes passwort"}, "code": {app()}}, 303, "")
	if strings.Contains(expect(chef, "GET", "/admin/users/password", nil, 200, ""), "mail-address") {
		t.Fatal("address offered without a mail server")
	}
	settings := notify.Mail{Host: "127.0.0.1", Port: smtp.Port, Security: notify.StartTLS, User: "box", From: "ubos@example.org", To: []string{"alle@example.org"}}
	if err := n.change(func(s *notifySettings) error { return n.setMail(s, settings, "sehr-geheim", "de") }); err != nil {
		t.Fatal(err)
	}
	expect(chef, "GET", "/admin/users/password", nil, 200, "mail-address")
	expect(chef, "POST", ownMailPath, url.Values{"address": {"kein"}, "code": {"000000"}}, 422, `value="kein"`)
	expect(chef, "POST", ownMailPath, url.Values{"address": {"chef@example.org"}, "code": {"000000"}}, 401, `value="chef@example.org"`)
	expect(chef, "POST", ownMailPath, url.Values{"address": {"chef@example.org"}, "code": {app()}}, 200, "Code aus der Mail an chef@example.org")
	expect(chef, "POST", ownMailConfirm, url.Values{"mail": {"1"}}, 401, "Code ungültig")
	expect(chef, "POST", ownMailConfirm, url.Values{"mail": {mail(1, "chef@example.org")}}, 200, "Mailadresse bestätigt.")

	// Known and unknown names get the same answer.
	gast := newAccountBrowser(t, f, origin)
	expect(gast, "GET", "/admin/login", nil, 200, `href="/admin/forgot"`)
	known := expect(gast, "POST", forgotPath, url.Values{"username": {"chef"}}, 200, "Code aus der Mail")
	unknown := expect(gast, "POST", forgotPath, url.Values{"username": {"niemand"}}, 200, "Code aus der Mail")
	if strings.Contains(known, `class="areas"`) {
		t.Fatal("navigation without a session")
	}
	if strings.ReplaceAll(known, `"chef"`, `"niemand"`) != unknown {
		t.Fatal("the answer tells which accounts exist")
	}
	code := mail(2, "chef@example.org")
	form := func(change ...string) url.Values {
		v := url.Values{"username": {"chef"}, "mail": {code}, "code": {""}, "password": {"ein neues passwort"}, "password2": {"ein neues passwort"}}
		for i := 0; i < len(change); i += 2 {
			v.Set(change[i], change[i+1])
		}
		return v
	}
	expect(gast, "POST", forgotNewPath, form("password2", "anders"), 422, "stimmen nicht überein")
	expect(gast, "POST", forgotNewPath, form(), 401, "Code ungültig")
	expect(gast, "POST", forgotNewPath, form("username", "niemand"), 401, "Code ungültig")
	expect(gast, "POST", forgotNewPath, form("code", app()), 200, "Passwort geändert")
	expect(chef, "GET", "/admin/overview", nil, 303, "/admin/login")
	if len(smtp.Messages()) != 2 {
		t.Fatal("mail for an unknown account")
	}
}
