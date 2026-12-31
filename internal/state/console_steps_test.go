package state

import (
	"errors"
	"testing"
	"time"
)

func TestConsoleLoginStepsShareTheirCounterAndEndWithTheCredential(t *testing.T) {
	a, _ := newAccountTest(t)
	ctx := t.Context()
	first := func() string {
		t.Helper()
		s, err := a.s.ConsoleLogin(ctx, "chef", a.pass["chef"], "", a.now)
		if !errors.Is(err, ErrConsoleCodeNeeded) || s.Principal.ID != "" || s.Credential == "" {
			t.Fatal(s, err)
		}
		return s.Credential
	}
	for range consoleFailuresMax - 1 {
		if _, err := a.s.ConsoleLoginCode(ctx, "chef", first(), "000000", a.now); !errors.Is(err, ErrConsoleLogin) {
			t.Fatal(err)
		}
	}
	credential := first()
	if _, err := a.s.ConsoleLogin(ctx, "chef", "ein falsches passwort", "", a.now); !errors.Is(err, ErrConsoleLogin) {
		t.Fatal(err)
	}
	if _, err := a.s.ConsoleLogin(ctx, "chef", a.pass["chef"], "", a.now); !errors.Is(err, ErrConsoleLogin) || errors.Is(err, ErrConsoleCodeNeeded) {
		t.Fatal("not locked", err)
	}
	if _, err := a.s.ConsoleLoginCode(ctx, "chef", credential, a.code("chef"), a.now); err == nil {
		t.Fatal("code opens a locked account")
	}
	a.now = a.now.Add(consoleLockout + time.Second)
	code := a.code("chef")
	s, err := a.s.ConsoleLoginCode(ctx, "chef", credential, code, a.now)
	if err != nil || s.Principal.ID != "chef" {
		t.Fatal(err)
	}
	// The credential of an open session goes on, a replaced one does not.
	later := a.now.Add(3 * consoleCredential)
	if _, err = a.s.AuthenticateIdentity(ctx, s.Credential, later); err == nil {
		t.Fatal("credential without end")
	}
	if err = a.s.KeepConsoleCredential(ctx, s.Credential, later); err != nil {
		t.Fatal(err)
	}
	if _, err = a.s.AuthenticateIdentity(ctx, s.Credential, later); err != nil {
		t.Fatal(err)
	}
	if err = a.s.RevokeIdentity(ctx, "chef", later); err != nil {
		t.Fatal(err)
	}
	_ = a.s.KeepConsoleCredential(ctx, s.Credential, later.Add(consoleCredential))
	if _, err = a.s.AuthenticateIdentity(ctx, s.Credential, later.Add(consoleCredential)); err == nil {
		t.Fatal("revoked credential goes on")
	}
}
