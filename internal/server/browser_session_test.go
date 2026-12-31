package server

import (
	"context"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoginAsksForTheCodeOnlyAfterThePassword(t *testing.T) {
	f, origin, secret := accountFixture(t)
	chef, other := newAccountBrowser(t, f, origin), newAccountBrowser(t, f, origin)
	want := func(a *accountBrowser, method, path string, form url.Values, status int, text string) string {
		t.Helper()
		got, body := a.do(method, path, form)
		if got != status || !strings.Contains(body, text) {
			t.Fatal(method, path, got, body)
		}
		return body
	}
	password := func(next string) url.Values {
		return url.Values{"username": {"chef"}, "password": {"ein eigenes passwort"}, "next": {next}}
	}
	for i := 0; ; i++ { // the listener needs a moment
		if r, err := chef.client.Get(origin + loginPath); err == nil {
			r.Body.Close()
			break
		} else if i == 50 {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if strings.Contains(want(chef, "GET", loginPath, nil, 200, `name="password"`), `name="code"`) {
		t.Fatal("first page asks for the code")
	}
	// The way back to a page goes through both steps.
	want(chef, "GET", "/admin/jobs?page=2", nil, 303, "/admin/login?next=%2Fadmin%2Fjobs%3Fpage%3D2")
	want(chef, "GET", "/admin/login?next=%2Fadmin%2Fjobs%3Fpage%3D2", nil, 200, `name="next" value="/admin/jobs?page=2"`)
	for _, bad := range []string{"https://evil.example/admin/", "//evil.example/admin/", "/admin/../x", "/admin/logout", "/admin/\\evil"} {
		if strings.Contains(want(chef, "GET", loginPath+"?next="+url.QueryEscape(bad), nil, 200, ""), `name="next"`) {
			t.Fatal("foreign way back", bad)
		}
	}
	wrong := password("")
	wrong.Set("password", "ein falsches passwort")
	want(chef, "POST", loginPath, wrong, 401, "Anmeldung abgelehnt")
	want(chef, "POST", loginPath, password("/admin/jobs?page=2"), 303, loginCodePath)
	want(chef, "GET", loginCodePath, nil, 200, `name="code"`)
	want(chef, "GET", "/admin/jobs", nil, 303, loginPath)
	// It belongs to this browser alone.
	want(other, "GET", loginCodePath, nil, 303, loginPath)
	want(other, "POST", loginCodePath, url.Values{"code": {totpCode(t, secret, time.Now())}}, 303, loginPath)
	want(chef, "POST", loginCodePath, url.Values{"code": {"000000"}}, 401, "Code abgelehnt")
	code := totpCode(t, secret, time.Now().Add(-30*time.Second))
	want(chef, "POST", loginCodePath, url.Values{"code": {code}}, 303, "/admin/jobs?page=2")
	want(chef, "GET", "/admin/jobs", nil, 200, "Aufträge")
	// The step is used up, even with another right code.
	want(chef, "GET", loginCodePath, nil, 303, loginPath)

	// Wrong codes lock the account like wrong passwords, and asking for the
	// password again does not start the count over.
	for i := range 5 {
		if i == 3 {
			want(other, "POST", loginPath, password(""), 303, loginCodePath)
		}
		if i == 0 {
			want(other, "POST", loginPath, password(""), 303, loginCodePath)
		}
		want(other, "POST", loginCodePath, url.Values{"code": {"000000"}}, 401, "")
	}
	want(other, "POST", loginPath, password(""), 401, "Anmeldung abgelehnt")
}

func TestLoginStepsAreBoundedAndEnd(t *testing.T) {
	var l loginSteps
	now := time.Now()
	begin := func(at time.Time) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		l.begin(w, loginStep{user: "chef"}, at)
		return w
	}
	first := begin(now)
	r := httptest.NewRequest("GET", "https://localhost"+loginCodePath, nil)
	r.AddCookie(first.Result().Cookies()[0])
	if _, ok := l.look(r, now.Add(loginStepLifetime-time.Second)); !ok {
		t.Fatal("step ends early")
	}
	if _, ok := l.look(r, now.Add(loginStepLifetime)); ok {
		t.Fatal("step does not end")
	}
	for i := range maxLoginSteps {
		begin(now.Add(time.Duration(i+1) * time.Millisecond))
	}
	if len(l.steps) != maxLoginSteps {
		t.Fatal(len(l.steps))
	}
	if _, ok := l.look(r, now); ok {
		t.Fatal("the oldest step did not make room")
	}
}

func TestSessionLimitIsChangedByAdministratorsAndHoldsAtOnce(t *testing.T) {
	f, origin, secret := accountFixture(t)
	dir := filepath.Join(t.TempDir(), "session")
	limit, err := newSessionLimit(dir)
	if err != nil {
		t.Fatal(err)
	}
	f.server.browser.limit = limit
	if limit.minutes() != 30 {
		t.Fatal("default", limit.minutes())
	}
	chef := newAccountBrowser(t, f, origin)
	for i := 0; i < 50; i++ {
		if r, err := chef.client.Get(origin + loginPath); err == nil {
			r.Body.Close()
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if code, body := chef.do("POST", loginPath, url.Values{"username": {"chef"}, "password": {"ein eigenes passwort"}, "code": {totpCode(t, secret, time.Now().Add(-30*time.Second))}}); code != 303 {
		t.Fatal(code, body)
	}
	if code, body := chef.do("GET", "/admin/users", nil); code != 200 || !strings.Contains(body, `<option value="30" selected>`) {
		t.Fatal(code, body)
	}
	for _, bad := range []url.Values{{"minutes": {"-1"}}, {"minutes": {"own"}, "own": {"0"}}, {"minutes": {"own"}, "own": {"1441"}}, {"minutes": {"own"}, "own": {""}}, {}} {
		if code, _ := chef.do("POST", sessionPath, bad); code != 422 || limit.minutes() != 30 {
			t.Fatal(bad, code)
		}
	}
	for _, c := range []struct {
		form url.Values
		want int
		text string
	}{{url.Values{"minutes": {"own"}, "own": {"7"}}, 7, `value="7"`}, {url.Values{"minutes": {"0"}, "own": {"7"}}, 0, `<option value="0" selected>`}, {url.Values{"minutes": {"5"}}, 5, `<option value="5" selected>`}} {
		if code, body := chef.do("POST", sessionPath, c.form); code != 303 || limit.minutes() != c.want {
			t.Fatal(c, code, body)
		}
		if _, body := chef.do("GET", "/admin/users", nil); !strings.Contains(body, c.text) {
			t.Fatal("page does not show", c.text)
		}
	}
	events, err := f.server.state.SystemEvents(context.Background(), []string{"session-"}, 10)
	if err != nil || len(events) != 3 || !events[0].OK {
		t.Fatal(events, err)
	}
	// Open sessions follow the setting without a new login.
	f.server.browser.sessions.SetAccountIdle(time.Millisecond)
	time.Sleep(5 * time.Millisecond)
	if code, body := chef.do("GET", "/admin/users", nil); code != 303 || !strings.HasPrefix(body, "/admin/login?next=%2Fadmin%2Fusers") {
		t.Fatal(code, body)
	}
	if code, body := chef.do("GET", loginPath, nil); code != 200 || !strings.Contains(body, "Sitzung beendet") {
		t.Fatal(code, body)
	}
	if err := os.WriteFile(filepath.Join(dir, sessionSettingsFile), []byte(`{"format":1,"minutes":-5}`), 0o600); err != nil || limit.minutes() != 30 {
		t.Fatal("damaged setting", limit.minutes(), err)
	}
}
