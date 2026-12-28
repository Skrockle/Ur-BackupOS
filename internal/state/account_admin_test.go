package state

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"

	"ur-backupos/internal/access"
)

type accountTest struct {
	t      *testing.T
	s      *Store
	now    time.Time
	secret map[string]string
	pass   map[string]string
}

// code moves the clock on, so every code is a new one.
func (a *accountTest) code(id string) string {
	a.t.Helper()
	a.now = a.now.Add(30 * time.Second)
	c, err := totp.GenerateCodeCustom(a.secret[id], a.now, totp.ValidateOpts{Period: 30, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1})
	if err != nil {
		a.t.Fatal(err)
	}
	return c
}

func (a *accountTest) login(id string) (VaultCaller, error) {
	a.t.Helper()
	code := ""
	if a.secret[id] != "" {
		code = a.code(id)
	}
	session, err := a.s.ConsoleLogin(context.Background(), id, a.pass[id], code, a.now)
	return VaultCaller{Principal: session.Principal, Fingerprint: session.Credential}, err
}

// enroll signs in with the one-time password and sets the account up.
func (a *accountTest) enroll(id, password string) VaultCaller {
	a.t.Helper()
	ctx := context.Background()
	a.secret[id], a.pass[id] = "", password
	c, err := a.login(id)
	if err != nil {
		a.t.Fatal(id, err)
	}
	a.pass[id] = "eigenes passwort " + id
	if err = a.s.ReplaceOnetimePassword(ctx, c.Fingerprint, a.pass[id], a.now); err != nil {
		a.t.Fatal(err)
	}
	if c, err = a.login(id); err != nil {
		a.t.Fatal(err)
	}
	uri, err := a.s.BeginConsoleFactor(ctx, c.Fingerprint, a.now)
	if err != nil {
		a.t.Fatal(err)
	}
	u, _ := url.Parse(uri)
	a.secret[id] = u.Query().Get("secret")
	if err = a.s.ConfirmConsoleFactor(ctx, c.Fingerprint, a.code(id), a.pass[id], a.now); err != nil {
		a.t.Fatal(err)
	}
	if c, err = a.login(id); err != nil {
		a.t.Fatal(err)
	}
	return c
}

func newAccountTest(t *testing.T) (*accountTest, VaultCaller) {
	t.Helper()
	s, _, _ := vaultFixture(t)
	t.Cleanup(func() { s.Close() })
	a := &accountTest{t: t, s: s, now: time.Now().UTC().Truncate(time.Second), secret: map[string]string{}, pass: map[string]string{}}
	if err := s.CreateConsoleAccount(context.Background(), access.Principal{ID: "chef", Role: access.Administrator}, "ein startpasswort", a.now); err != nil {
		t.Fatal(err)
	}
	return a, a.enroll("chef", "ein startpasswort")
}

func TestAccountAdministrationKeepsAnAdministratorAndEndsSessions(t *testing.T) {
	a, chef := newAccountTest(t)
	ctx := context.Background()
	change := func(c VaultCaller, action AccountAction, p access.Principal) (string, error) {
		t.Helper()
		return a.s.ChangeConsoleAccount(ctx, c, a.code(c.Principal.ID), action, p, a.now)
	}
	must := func(c VaultCaller, action AccountAction, p access.Principal) string {
		t.Helper()
		password, err := change(c, action, p)
		if err != nil {
			t.Fatal(action, err)
		}
		return password
	}
	operator := access.Principal{ID: "olga", Role: access.BackupOperator, SourceIDs: []string{"nas-1"}, RepositoryIDs: []string{"local-1"}}
	password := must(chef, AccountCreate, operator)
	if len(password) != 23 {
		t.Fatal("one-time password", len(password))
	}
	olga := a.enroll("olga", password)

	// Nobody but an administrator, never with a used or missing code.
	if _, err := change(olga, AccountReset, access.Principal{ID: "chef"}); err == nil {
		t.Fatal("operator changed an account")
	}
	used := a.code("chef")
	if _, err := a.s.ChangeConsoleAccount(ctx, chef, used, AccountDisable, access.Principal{ID: "olga"}, a.now); err != nil {
		t.Fatal(err)
	}
	for _, code := range []string{used, "", "abcdef"} {
		if _, err := a.s.ChangeConsoleAccount(ctx, chef, code, AccountEnable, access.Principal{ID: "olga"}, a.now); !errors.Is(err, ErrConsoleLogin) {
			t.Fatal("code", code, err)
		}
	}
	local := LocalVaultCaller()
	bootstrap := VaultCaller{Principal: access.Principal{ID: "chef", Role: access.Administrator}, Fingerprint: strings.Repeat("b", 64), Bootstrap: true}
	for _, c := range []VaultCaller{local, bootstrap} {
		if _, err := a.s.ChangeConsoleAccount(ctx, c, a.code("chef"), AccountEnable, access.Principal{ID: "olga"}, a.now); err == nil {
			t.Fatal("caller without account accepted")
		}
	}

	// Disabled: the session is over, the sign-in refused, also much later.
	if _, err := a.s.AuthenticateIdentity(ctx, olga.Fingerprint, a.now); err == nil {
		t.Fatal("session survived")
	}
	if _, err := a.login("olga"); err == nil {
		t.Fatal("disabled account signed in")
	}
	list, err := a.s.ConsoleAccounts(ctx, chef, a.now)
	if err != nil || len(list) != 2 || list[0].ID != "chef" || list[0].Disabled || !list[1].Disabled || !list[1].Factor || list[1].SourceIDs[0] != "nas-1" {
		t.Fatal(list, err)
	}
	must(chef, AccountReset, access.Principal{ID: "olga"})
	if list, _ = a.s.ConsoleAccounts(ctx, chef, a.now); !list[1].Disabled {
		t.Fatal("reset opened a disabled account")
	}
	password = must(chef, AccountReset, access.Principal{ID: "olga"})
	must(chef, AccountEnable, access.Principal{ID: "olga"})
	olga = a.enroll("olga", password)

	// A stolen session must not enroll the new factor after a reset.
	password = must(chef, AccountReset, access.Principal{ID: "olga"})
	if _, err = a.s.BeginConsoleFactor(ctx, olga.Fingerprint, a.now); err == nil {
		t.Fatal("old session enrolls the new factor")
	}
	a.enroll("olga", password)
	if _, err = a.s.AuthenticateIdentity(ctx, olga.Fingerprint, a.now); err == nil {
		t.Fatal("old session revived by the next sign-in")
	}

	// The own account stays out of reach, so one administrator always remains.
	for _, action := range []AccountAction{AccountRights, AccountReset, AccountDisable, AccountRemove} {
		if _, err = change(chef, action, access.Principal{ID: "chef", Role: access.Administrator}); !errors.Is(err, ErrAccountSelf) {
			t.Fatal("own account", action, err)
		}
	}
	must(chef, AccountRights, access.Principal{ID: "olga", Role: access.Administrator})
	olga, err = a.login("olga")
	if err != nil || olga.Principal.Role != access.Administrator || len(olga.Principal.SourceIDs) != 0 {
		t.Fatal(olga.Principal, err)
	}
	must(olga, AccountRights, access.Principal{ID: "chef", Role: access.Auditor, SourceIDs: []string{"nas-1"}, RepositoryIDs: []string{"local-1"}})
	if _, err = change(chef, AccountRemove, access.Principal{ID: "olga"}); err == nil {
		t.Fatal("former administrator acts with old rights")
	}
	if err = a.s.RevokeIdentityAuthorized(ctx, "chef", olga.Principal, olga.Fingerprint, false, a.now); err == nil {
		t.Fatal("account revoked without a code")
	}
	must(olga, AccountRemove, access.Principal{ID: "chef"})
	if _, err = a.login("chef"); err == nil {
		t.Fatal("removed account signed in")
	}
	if _, err = change(olga, AccountCreate, access.Principal{ID: "chef", Role: access.Administrator}); !errors.Is(err, ErrAccountName) {
		t.Fatal("name used again", err)
	}
	if _, err = change(olga, AccountCreate, access.Principal{ID: "agent-x", Role: access.Agent, SourceIDs: []string{"nas-1"}, RepositoryIDs: []string{"local-1"}}); err == nil {
		t.Fatal("agent as account")
	}
	if _, err = change(olga, AccountCreate, access.Principal{ID: "neu", Role: access.Auditor, SourceIDs: []string{"missing"}, RepositoryIDs: []string{"local-1"}}); err == nil {
		t.Fatal("unknown source")
	}

	seen := map[string]int{}
	for _, e := range systemEvents(t, a.s) {
		if e.Actor == "" || e.JobID == "" || !e.Accepted {
			t.Fatal(e)
		}
		seen[e.Subject]++
	}
	if seen["user-create"] != 1 || seen["user-reset"] != 3 || seen["user-disable"] != 1 || seen["user-enable"] != 1 || seen["user-rights"] != 2 || seen["user-remove"] != 1 {
		t.Fatal(seen)
	}
	dir := a.s.Directory()
	if err = a.s.Close(); err != nil {
		t.Fatal(err)
	}
	if a.s, err = Open(ctx, dir); err != nil {
		t.Fatal("state no longer opens", err)
	}
	a.s.Close()
}

func TestWrongCodesLockTheAccountAndOwnPasswordEndsSessions(t *testing.T) {
	a, chef := newAccountTest(t)
	ctx := context.Background()
	own := func(old, code, password string) error {
		return a.s.ChangeOwnPassword(ctx, chef.Fingerprint, old, code, password, a.now)
	}
	if err := own(a.pass["chef"], a.code("chef"), "kurz"); !errors.Is(err, ErrConsolePassword) {
		t.Fatal(err)
	}
	if err := own("falsches passwort", a.code("chef"), "ein neues passwort"); !errors.Is(err, ErrConsoleLogin) {
		t.Fatal("wrong old password", err)
	}
	if err := own(a.pass["chef"], a.code("chef"), "ein neues passwort"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.s.AuthenticateIdentity(ctx, chef.Fingerprint, a.now); err == nil {
		t.Fatal("session survived")
	}
	if _, err := a.login("chef"); err == nil {
		t.Fatal("old password")
	}
	a.pass["chef"] = "ein neues passwort"
	chef, err := a.login("chef")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < consoleFailuresMax; i++ {
		if _, err = a.s.ChangeConsoleAccount(ctx, chef, "000000", AccountCreate, access.Principal{ID: "neu", Role: access.Administrator}, a.now); !errors.Is(err, ErrConsoleLogin) {
			t.Fatal(err)
		}
	}
	if _, err = a.s.ChangeConsoleAccount(ctx, chef, a.code("chef"), AccountCreate, access.Principal{ID: "neu", Role: access.Administrator}, a.now); !errors.Is(err, ErrConsoleLogin) {
		t.Fatal("no lockout", err)
	}
	a.now = a.now.Add(consoleLockout)
	if _, err = a.s.ChangeConsoleAccount(ctx, chef, a.code("chef"), AccountCreate, access.Principal{ID: "neu", Role: access.Administrator}, a.now); err != nil {
		t.Fatal(err)
	}
}

func TestRescueAtTheDeviceReopensOnlyAdministrators(t *testing.T) {
	a, old := newAccountTest(t)
	ctx := context.Background()
	if err := a.s.CreateConsoleAccount(ctx, access.Principal{ID: "pruefer", Role: access.BackupOperator, SourceIDs: []string{"nas-1"}, RepositoryIDs: []string{"local-1"}}, "ein startpasswort", a.now); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"pruefer", "niemand"} {
		if password, names, err := a.s.RescueAdministrator(ctx, id, a.now); !errors.Is(err, ErrNoAdministrator) || password != "" || strings.Join(names, " ") != "chef" {
			t.Fatal(id, password, names, err)
		}
	}
	if _, err := a.s.db.Exec("UPDATE console_accounts SET locked_until=? WHERE identity_id='chef'", accountDisabled); err != nil {
		t.Fatal(err)
	}
	password, _, err := a.s.RescueAdministrator(ctx, "chef", a.now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.s.ConsoleAccounts(ctx, old, a.now); err == nil {
		t.Fatal("old session survives")
	}
	if _, err = a.login("chef"); err == nil {
		t.Fatal("old password and factor still valid")
	}
	a.enroll("chef", password)
	var events int
	if a.s.db.QueryRow("SELECT count(*) FROM vault_events WHERE actor='local-admin' AND subject='user-reset' AND job_id='chef'").Scan(&events) != nil || events != 1 {
		t.Fatal("not recorded", events)
	}
}
