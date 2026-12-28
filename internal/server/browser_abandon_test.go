package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/state"
)

// abandonConsole serves the console of a server with an aborted restore to the
// account chef, with or without a second factor.
func abandonConsole(t *testing.T, factor bool) (o *agentPlanOwner, call func(role access.Role, method, path string, form url.Values) (int, string), secret, job, execution string) {
	t.Helper()
	ctx := context.Background()
	o, f, job, execution, _ := abortedPlan(t, "a", "b")
	past := time.Now().Add(-10 * time.Minute)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(f.store.CreateConsoleAccount(ctx, access.Principal{ID: "chef", Role: access.Administrator}, "ein startpasswort", past))
	s, err := f.store.ConsoleLogin(ctx, "chef", "ein startpasswort", "", past)
	must(err)
	must(f.store.ReplaceOnetimePassword(ctx, s.Credential, "ein eigenes passwort", past))
	s, err = f.store.ConsoleLogin(ctx, "chef", "ein eigenes passwort", "", past)
	must(err)
	if factor {
		uri, err := f.store.BeginConsoleFactor(ctx, s.Credential, past)
		must(err)
		u, _ := url.Parse(uri)
		secret = u.Query().Get("secret")
		must(f.store.ConfirmConsoleFactor(ctx, s.Credential, totpCode(t, secret, past), "ein eigenes passwort", past))
		s, err = f.store.ConsoleLogin(ctx, "chef", "ein eigenes passwort", totpCode(t, secret, time.Now().Add(-time.Minute)), time.Now().Add(-time.Minute))
		must(err)
	}
	b := &browserUI{store: f.store, plans: o, managed: true}
	call = func(role access.Role, method, path string, form url.Values) (int, string) {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		if form != nil {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			must(r.ParseForm())
		}
		p := access.Principal{ID: "chef", Role: role}
		c := state.VaultCaller{Principal: p, Fingerprint: s.Credential}
		v := browserView{Language: "de", CSRF: "token", Accounts: true, HasFactor: factor, Principal: p, CanManage: role == access.Administrator}
		w := httptest.NewRecorder()
		fail := func(code int, text string) { http.Error(w, text, code) }
		if strings.HasPrefix(path, abandonPath) {
			b.abandonPage(w, r, c, v, fail)
		} else if !b.workspaceRoute(w, r, c, &v, fail) {
			t.Fatal("no page", path)
		}
		return w.Code, w.Header().Get("Location") + w.Body.String()
	}
	return o, call, secret, job, execution
}

func TestAbortIsConfirmedWithAFreshCode(t *testing.T) {
	o, call, secret, job, execution := abandonConsole(t, true)
	detail, button := "/admin/jobs/detail?id="+job, `href="/admin/jobs/abandon?id=`+job+`"`
	if code, body := call(access.Administrator, "GET", detail, nil); code != 200 || strings.Contains(body, button) {
		t.Fatal("button before the startup check", code)
	}
	startPlans(t, o)
	waitPhase(t, o, PlansActive)
	if code, body := call(access.Administrator, "GET", detail, nil); code != 200 || !strings.Contains(body, button) {
		t.Fatal("no button", code, body)
	}
	if _, body := call(access.Administrator, "GET", "/admin/jobs/detail?id=point", nil); strings.Contains(body, "/admin/jobs/abandon") {
		t.Fatal("button on a finished backup")
	}
	if code, body := call(access.Administrator, "GET", abandonPath+"?id="+job, nil); code != 200 || !strings.Contains(body, execution) || !strings.Contains(body, "Unvollständig und ungeprüft.") || !strings.Contains(body, "one-time-code") {
		t.Fatal(code, body)
	}
	good := func() url.Values {
		return url.Values{"id": {job}, "execution": {execution}, "code": {totpCode(t, secret, time.Now())}}
	}
	for name, c := range map[string]struct {
		role   access.Role
		change func(url.Values)
		want   int
	}{
		"no right":          {access.Auditor, func(url.Values) {}, 403},
		"wrong code":        {access.Administrator, func(f url.Values) { f.Set("code", "000000") }, 401},
		"no code":           {access.Administrator, func(f url.Values) { f.Del("code") }, 401},
		"another execution": {access.Administrator, func(f url.Values) { f.Set("execution", strings.Repeat("0", 32)) }, 409},
		"another job":       {access.Administrator, func(f url.Values) { f.Set("id", "point") }, 409},
		"unknown job":       {access.Administrator, func(f url.Values) { f.Set("id", "missing") }, 409},
	} {
		form := good()
		c.change(form)
		if code, body := call(c.role, "POST", abandonPath, form); code != c.want {
			t.Fatal(name, code, body)
		}
	}
	if _, ok := o.abandonable(context.Background(), job); !ok {
		t.Fatal("a refused request changed the job")
	}
	form := good()
	if code, body := call(access.Administrator, "POST", abandonPath, form); code != 303 || !strings.HasPrefix(body, detail) {
		t.Fatal(code, body)
	}
	if code, _ := call(access.Administrator, "POST", abandonPath, form); code != 303 {
		t.Fatal("second confirmation", code)
	}
	if code, body := call(access.Administrator, "GET", detail, nil); code != 200 || strings.Contains(body, "/admin/jobs/abandon") || !strings.Contains(body, "Abbruch bestätigt.") {
		t.Fatal(code, body)
	}
	events, err := o.store.VaultAudit(context.Background(), state.LocalVaultCaller())
	if err != nil {
		t.Fatal(err)
	}
	var seen []string
	for _, e := range events {
		if e.Subject == "restore-abandon" {
			seen = append(seen, e.Actor+" "+e.Action+" "+e.JobID)
		}
	}
	if len(seen) != 2 || !contains(seen, "chef system.requested "+job) || !contains(seen, "chef system.completed "+job) {
		t.Fatal(seen)
	}
}

func TestAbortIsConfirmedWithThePasswordWithoutAFactor(t *testing.T) {
	o, call, _, job, execution := abandonConsole(t, false)
	startPlans(t, o)
	waitPhase(t, o, PlansActive)
	code, body := call(access.Administrator, "GET", abandonPath+"?id="+job, nil)
	if code != 200 || !strings.Contains(body, `type="password"`) || strings.Contains(body, "one-time-code") {
		t.Fatal(code, body)
	}
	for given, want := range map[string]int{"": 401, "000000": 401, "ein falsches passwort": 401} {
		if code, _ := call(access.Administrator, "POST", abandonPath, url.Values{"id": {job}, "execution": {execution}, "code": {given}}); code != want || o.confirmed(job) {
			t.Fatal(given, code)
		}
	}
	if code, body := call(access.Administrator, "POST", abandonPath, url.Values{"id": {job}, "execution": {execution}, "code": {"ein eigenes passwort"}}); code != 303 || !o.confirmed(job) {
		t.Fatal(code, body)
	}
}
