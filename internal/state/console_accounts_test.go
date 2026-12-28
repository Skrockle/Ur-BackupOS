package state

import (
	"context"
	"errors"
	"net/url"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"

	"ur-backupos/internal/access"
)

func TestConsoleAccountPasswordFactorLockoutAndRevocation(t *testing.T) {
	s, dir := testStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	admin := access.Principal{ID: "justus", Role: access.Administrator}
	if s.CreateConsoleAccount(ctx, admin, "short", now) == nil {
		t.Fatal("weak password accepted")
	}
	if s.CreateConsoleAccount(ctx, access.Principal{ID: "agent1", Role: access.Agent, SourceIDs: []string{"a"}, RepositoryIDs: []string{"a"}}, "correct horse battery", now) == nil {
		t.Fatal("agent console account accepted")
	}
	if err := s.CreateConsoleAccount(ctx, admin, "correct horse battery", now); err != nil {
		t.Fatal(err)
	}
	if s.CreateConsoleAccount(ctx, admin, "correct horse battery", now) == nil {
		t.Fatal("duplicate account")
	}
	if _, err := s.ConsoleLogin(ctx, "nobody", "correct horse battery", "", now); !errors.Is(err, ErrConsoleLogin) {
		t.Fatal("unknown account", err)
	}
	// First sign-in: the start password opens nothing but the form for an own one.
	first, err := s.ConsoleLogin(ctx, "justus", "correct horse battery", "", now)
	if err != nil || !first.Onetime || first.Principal.Role != access.Administrator {
		t.Fatal("first login", first, err)
	}
	if p, err := s.AuthenticateIdentity(ctx, first.Credential, now); err != nil || p.ID != "justus" {
		t.Fatal("console credential must authenticate like a certificate", err)
	}
	if _, err := s.BeginConsoleFactor(ctx, first.Credential, now); err == nil {
		t.Fatal("factor before an own password")
	}
	if err := s.ConfirmConsoleProof(ctx, first.Credential, "correct horse battery", now); err == nil {
		t.Fatal("start password proves something")
	}
	if err := s.ReplaceOnetimePassword(ctx, first.Credential, "short", now); !errors.Is(err, ErrConsolePassword) {
		t.Fatal("weak new password accepted", err)
	}
	if err := s.ReplaceOnetimePassword(ctx, first.Credential, "correct horse battery", now); !errors.Is(err, ErrConsolePassword) {
		t.Fatal("start password kept", err)
	}
	if err := s.ReplaceOnetimePassword(ctx, first.Credential, "a new long passphrase", now); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AuthenticateIdentity(ctx, first.Credential, now); err == nil {
		t.Fatal("session with the start password survived")
	}
	first, err = s.ConsoleLogin(ctx, "justus", "a new long passphrase", "", now)
	if err != nil || first.Onetime {
		t.Fatal("login without factor", err)
	}
	if err := s.ReplaceOnetimePassword(ctx, first.Credential, "yet another passphrase", now); err == nil {
		t.Fatal("own password replaced without a proof")
	}
	uri, err := s.BeginConsoleFactor(ctx, first.Credential, now)
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(uri)
	secret := u.Query().Get("secret")
	if secret == "" {
		t.Fatal("no secret in otpauth URI")
	}
	code, _ := totp.GenerateCode(secret, now)
	if s.ConfirmConsoleFactor(ctx, first.Credential, "000000", "a new long passphrase", now) == nil && code != "000000" {
		t.Fatal("wrong code confirmed")
	}
	// An open session alone must not enroll a factor.
	if err := s.ConfirmConsoleFactor(ctx, first.Credential, code, "correct horse battery", now); !errors.Is(err, ErrConsoleLogin) {
		t.Fatal("factor without the password", err)
	}
	if _, factor, err := s.ConsoleSecurity(ctx, first.Credential); err != nil || factor {
		t.Fatal("rejected enrollment changed the account", factor, err)
	}
	if err := s.ConfirmConsoleFactor(ctx, first.Credential, code, "a new long passphrase", now); err != nil {
		t.Fatal(err)
	}
	if _, err := s.BeginConsoleFactor(ctx, first.Credential, now); err == nil {
		t.Fatal("confirmed factor replaced without reset")
	}
	// The confirming code step is used: next login needs a later code.
	if _, err := s.ConsoleLogin(ctx, "justus", "a new long passphrase", code, now); err == nil {
		t.Fatal("code replay accepted")
	}
	later := now.Add(31 * time.Second)
	next, _ := totp.GenerateCode(secret, later)
	if _, err := s.ConsoleLogin(ctx, "justus", "a new long passphrase", "", later); err == nil {
		t.Fatal("missing factor accepted")
	}
	if _, err := s.ConsoleLogin(ctx, "justus", "correct horse battery", next, later); err == nil {
		t.Fatal("start password still opens the account")
	}
	ok, err := s.ConsoleLogin(ctx, "justus", "a new long passphrase", next, later)
	if err != nil || ok.Onetime {
		t.Fatal("full login", err)
	}
	// Five failures lock the account, even for the right password.
	for i := 0; i < 5; i++ {
		_, _ = s.ConsoleLogin(ctx, "justus", "wrong password!!", "", later)
	}
	again := later.Add(31 * time.Second)
	code3, _ := totp.GenerateCode(secret, again)
	if _, err := s.ConsoleLogin(ctx, "justus", "correct horse battery", code3, again); err == nil {
		t.Fatal("locked account signed in")
	}
	// Local reset lifts the lock and removes the factor.
	if err := s.ResetConsoleAccount(ctx, "justus", "another long password", again); err != nil {
		t.Fatal(err)
	}
	reset, err := s.ConsoleLogin(ctx, "justus", "another long password", "", again)
	if err != nil || !reset.Onetime {
		t.Fatal("reset login", err)
	}
	// Revocation of the identity ends console access at once.
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, dir)
	if err != nil {
		t.Fatal("console accounts must survive reopen", err)
	}
	defer reopened.Close()
	if _, err := reopened.db.Exec("UPDATE identities SET state='revoked',revoked_at=?,revoked_by='local-admin' WHERE id='justus'", again.Unix()); err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.ConsoleLogin(ctx, "justus", "another long password", "", again); err == nil {
		t.Fatal("revoked identity signed in")
	}
}
