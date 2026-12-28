package state

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"ur-backupos/internal/access"
)

func TestFirstSetupHasExactlyOneWinnerAndNeverReopens(t *testing.T) {
	s, dir := testStore(t)
	ctx, now := context.Background(), time.Now().UTC().Truncate(time.Second)
	if open, at, err := s.Setup(ctx); err != nil || open || !at.IsZero() {
		t.Fatal("a state without the marker offers the setup", open, at, err)
	}
	if err := s.CompleteSetup(ctx, "admin", "ein eigenes passwort", now); !errors.Is(err, ErrSetupClosed) {
		t.Fatal(err)
	}
	if err := s.OpenSetup(ctx, now); err != nil {
		t.Fatal(err)
	}
	if err := s.CompleteSetup(ctx, "admin", "kurz", now); !errors.Is(err, ErrConsolePassword) {
		t.Fatal(err)
	}
	if err := s.CompleteSetup(ctx, "local-admin", "ein eigenes passwort", now); err == nil {
		t.Fatal("reserved name")
	}
	if open, _, err := s.Setup(ctx); err != nil || !open {
		t.Fatal("refused attempts close the setup", err)
	}
	names := []string{"anna", "bert"}
	results := make([]error, 2)
	var wait sync.WaitGroup
	for i, name := range names {
		wait.Go(func() { results[i] = s.CompleteSetup(ctx, name, "ein eigenes passwort", now) })
	}
	wait.Wait()
	winner := 0
	if results[0] != nil {
		winner = 1
	}
	if results[winner] != nil || !errors.Is(results[1-winner], ErrSetupClosed) {
		t.Fatal(results)
	}
	session, err := s.ConsoleLogin(ctx, names[winner], "ein eigenes passwort", "", now)
	if err != nil || session.Onetime || session.Principal.Role != access.Administrator {
		t.Fatal(session, err)
	}
	if _, err = s.ConsoleLogin(ctx, names[1-winner], "ein eigenes passwort", "", now); err == nil {
		t.Fatal("two administrators")
	}
	if err = s.OpenSetup(ctx, now); !errors.Is(err, ErrSetupClosed) {
		t.Fatal("opened again", err)
	}
	// A marker that comes back, by whatever way, opens nothing.
	if _, err = s.db.Exec("INSERT INTO appliance_setup VALUES(1,?)", now.Unix()); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if s, err = Open(ctx, dir); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if open, at, err := s.Setup(ctx); err != nil || open || !at.Equal(now) {
		t.Fatal(open, at, err)
	}
	if err = s.CompleteSetup(ctx, "carl", "ein eigenes passwort", now); !errors.Is(err, ErrSetupClosed) {
		t.Fatal(err)
	}
}

func TestCriticalStepsTakeThePasswordOnlyWithoutAFactor(t *testing.T) {
	a, chef := newAccountTest(t)
	ctx := context.Background()
	// With a factor the password proves nothing.
	if err := a.s.ConfirmConsoleProof(ctx, chef.Fingerprint, a.pass["chef"], a.now); !errors.Is(err, ErrConsoleLogin) {
		t.Fatal(err)
	}
	if err := a.s.ConfirmConsoleProof(ctx, chef.Fingerprint, a.code("chef"), a.now); err != nil {
		t.Fatal(err)
	}
	if err := a.s.RemoveConsoleFactor(ctx, chef.Fingerprint, a.pass["chef"], a.now); !errors.Is(err, ErrConsoleLogin) {
		t.Fatal("factor removed by password", err)
	}
	if err := a.s.RemoveConsoleFactor(ctx, chef.Fingerprint, a.code("chef"), a.now); err != nil {
		t.Fatal(err)
	}
	if _, err := a.s.AuthenticateIdentity(ctx, chef.Fingerprint, a.now); err == nil {
		t.Fatal("session survived")
	}
	a.secret["chef"] = ""
	chef, err := a.login("chef")
	if err != nil {
		t.Fatal(err)
	}
	neu := access.Principal{ID: "neu", Role: access.Administrator}
	for _, given := range []string{"", "000000", "falsches passwort"} {
		if _, err = a.s.ChangeConsoleAccount(ctx, chef, given, AccountCreate, neu, a.now); !errors.Is(err, ErrConsoleLogin) {
			t.Fatal(given, err)
		}
	}
	password, err := a.s.ChangeConsoleAccount(ctx, chef, a.pass["chef"], AccountCreate, neu, a.now)
	if err != nil {
		t.Fatal(err)
	}
	a.pass["neu"] = password
	c, err := a.login("neu")
	if err != nil {
		t.Fatal(err)
	}
	if onetime, _, err := a.s.ConsoleSecurity(ctx, c.Fingerprint); err != nil || !onetime {
		t.Fatal("password set by somebody else", onetime, err)
	}
	for range consoleFailuresMax {
		if err = a.s.ConfirmConsoleProof(ctx, chef.Fingerprint, "falsches passwort", a.now); !errors.Is(err, ErrConsoleLogin) {
			t.Fatal(err)
		}
	}
	if err = a.s.ConfirmConsoleProof(ctx, chef.Fingerprint, a.pass["chef"], a.now); !errors.Is(err, ErrConsoleLogin) {
		t.Fatal("no lockout", err)
	}
	a.now = a.now.Add(consoleLockout)
	if err = a.s.ChangeOwnPassword(ctx, chef.Fingerprint, a.pass["chef"], "", "ein neues passwort", a.now); err != nil {
		t.Fatal(err)
	}
}
