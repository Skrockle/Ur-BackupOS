package state

import (
	"context"
	"errors"
	"testing"
	"time"

	"ur-backupos/internal/access"
)

func (a *accountTest) address(id, address string) VaultCaller {
	a.t.Helper()
	ctx := context.Background()
	c, err := a.login(id)
	if err != nil {
		a.t.Fatal(err)
	}
	given := a.pass[id]
	if a.secret[id] != "" {
		given = a.code(id)
	}
	code, err := a.s.BeginRecoveryAddress(ctx, c.Fingerprint, given, address, a.now)
	if err != nil {
		a.t.Fatal(err)
	}
	if err = a.s.ConfirmRecoveryAddress(ctx, c.Fingerprint, code, a.now); err != nil {
		a.t.Fatal(err)
	}
	return c
}

func TestRecoveryByMail(t *testing.T) {
	a, chef := newAccountTest(t)
	ctx := context.Background()
	request := func(id string) (string, string) {
		t.Helper()
		address, code, err := a.s.RequestPasswordCode(ctx, id, a.now)
		if err != nil || (address == "") != (code == "") {
			t.Fatal(address, code, err)
		}
		return address, code
	}
	for _, id := range []string{"chef", "niemand", "Kein Name", ""} {
		if address, _ := request(id); address != "" {
			t.Fatal("code without an address", id)
		}
	}
	// An address needs the proof, and it counts only after its own code.
	if _, err := a.s.BeginRecoveryAddress(ctx, chef.Fingerprint, a.pass["chef"], "chef@example.org", a.now); !errors.Is(err, ErrConsoleLogin) {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "x", "chef example.org", "a@b\r\nc"} {
		if _, err := a.s.BeginRecoveryAddress(ctx, chef.Fingerprint, a.code("chef"), bad, a.now); err == nil {
			t.Fatal(bad)
		}
	}
	code, err := a.s.BeginRecoveryAddress(ctx, chef.Fingerprint, a.code("chef"), "chef@example.org", a.now)
	if err != nil {
		t.Fatal(err)
	}
	if address, pending, err := a.s.RecoveryAddress(ctx, chef.Fingerprint, a.now); err != nil || address != "" || pending != "chef@example.org" {
		t.Fatal(address, pending, err)
	}
	if address, _ := request("chef"); address != "" {
		t.Fatal("unconfirmed address used")
	}
	// The code for the address opens nothing, and guessing does not use it up.
	for range recoveryTries + 1 {
		if err = a.s.RecoverPassword(ctx, "chef", code, a.code("chef"), "ein neues passwort", a.now); !errors.Is(err, ErrConsoleLogin) {
			t.Fatal(err)
		}
	}
	if err = a.s.ConfirmRecoveryAddress(ctx, chef.Fingerprint, "x"+code, a.now); !errors.Is(err, ErrConsoleCode) {
		t.Fatal(err)
	}
	if err = a.s.ConfirmRecoveryAddress(ctx, chef.Fingerprint, code[:4]+" "+code[4:], a.now); err != nil {
		t.Fatal(err)
	}

	address, code := request("chef")
	if address != "chef@example.org" {
		t.Fatal(address)
	}
	if err = a.s.RecoverPassword(ctx, "chef", code, "", "ein neues passwort", a.now); !errors.Is(err, ErrConsoleLogin) {
		t.Fatal("the mail replaces the second factor", err)
	}
	if err = a.s.RecoverPassword(ctx, "chef", code, "", "kurz", a.now); !errors.Is(err, ErrConsolePassword) {
		t.Fatal(err)
	}
	if err = a.s.ConfirmRecoveryAddress(ctx, chef.Fingerprint, code, a.now); !errors.Is(err, ErrConsoleCode) {
		t.Fatal("reset code confirms an address", err)
	}
	if err = a.s.RecoverPassword(ctx, "chef", code, a.code("chef"), "ein neues passwort", a.now); err != nil {
		t.Fatal(err)
	}
	if _, err = a.s.AuthenticateIdentity(ctx, chef.Fingerprint, a.now); err == nil {
		t.Fatal("session survived")
	}
	if _, err = a.login("chef"); err == nil {
		t.Fatal("old password still opens")
	}
	a.pass["chef"] = "ein neues passwort"
	if _, err = a.login("chef"); err != nil {
		t.Fatal(err)
	}
	if err = a.s.RecoverPassword(ctx, "chef", code, a.code("chef"), "noch ein passwort", a.now); !errors.Is(err, ErrConsoleLogin) {
		t.Fatal("code used twice", err)
	}

	// Three codes an hour, counted with the one for the address.
	if address, _ = request("chef"); address == "" {
		t.Fatal("third code")
	}
	if address, _ = request("chef"); address != "" {
		t.Fatal("fourth code within the hour")
	}
	a.now = a.now.Add(time.Hour)
	_, code = request("chef")
	for range recoveryTries {
		_ = a.s.RecoverPassword(ctx, "chef", "00000000x", a.code("chef"), "noch ein passwort", a.now)
	}
	if err = a.s.RecoverPassword(ctx, "chef", code, a.code("chef"), "noch ein passwort", a.now); !errors.Is(err, ErrConsoleLogin) {
		t.Fatal("no limit for guesses", err)
	}
	_, code = request("chef")
	a.now = a.now.Add(RecoveryCodeValid)
	if err = a.s.RecoverPassword(ctx, "chef", code, a.code("chef"), "noch ein passwort", a.now); !errors.Is(err, ErrConsoleLogin) {
		t.Fatal("expired code", err)
	}
	c, err := a.login("chef")
	if err != nil {
		t.Fatal(err)
	}
	if err = a.s.RemoveRecoveryAddress(ctx, c.Fingerprint, a.code("chef"), a.now); err != nil {
		t.Fatal(err)
	}
	a.now = a.now.Add(time.Hour)
	if address, _ = request("chef"); address != "" {
		t.Fatal("removed address used")
	}
}

func TestRecoveryByMailLiftsALockoutButNeverADisabledAccount(t *testing.T) {
	a, _ := newAccountTest(t)
	ctx := context.Background()
	change := func(action AccountAction) string {
		t.Helper()
		chef, err := a.login("chef")
		if err != nil {
			t.Fatal(err)
		}
		password, err := a.s.ChangeConsoleAccount(ctx, chef, a.code("chef"), action, access.Principal{ID: "anna", Role: access.Administrator}, a.now)
		if err != nil {
			t.Fatal(err)
		}
		return password
	}
	start := change(AccountCreate)
	a.enroll("anna", start)
	a.address("anna", "anna@example.org")
	good := a.pass["anna"]
	a.pass["anna"] = "falsch"
	for range consoleFailuresMax {
		_, _ = a.login("anna")
	}
	a.pass["anna"] = good
	if _, err := a.login("anna"); err == nil {
		t.Fatal("no lockout")
	}
	_, code, err := a.s.RequestPasswordCode(ctx, "anna", a.now)
	if err != nil || code == "" {
		t.Fatal(err)
	}
	a.pass["anna"] = "ein neues passwort"
	if err = a.s.RecoverPassword(ctx, "anna", code, a.code("anna"), a.pass["anna"], a.now); err != nil {
		t.Fatal(err)
	}
	if _, err = a.login("anna"); err != nil {
		t.Fatal(err)
	}
	// A code that is on its way does not reopen what an administrator closed.
	a.now = a.now.Add(time.Hour)
	if _, code, err = a.s.RequestPasswordCode(ctx, "anna", a.now); err != nil || code == "" {
		t.Fatal(err)
	}
	change(AccountDisable)
	if err = a.s.RecoverPassword(ctx, "anna", code, a.code("anna"), a.pass["anna"], a.now); !errors.Is(err, ErrConsoleLogin) {
		t.Fatal(err)
	}
	if address, _, err := a.s.RequestPasswordCode(ctx, "anna", a.now); err != nil || address != "" {
		t.Fatal("code for a disabled account", err)
	}
	// A reset by an administrator takes the address away as well.
	change(AccountEnable)
	change(AccountReset)
	if address, _, err := a.s.RequestPasswordCode(ctx, "anna", a.now); err != nil || address != "" {
		t.Fatal("address survived a reset", err)
	}
}
