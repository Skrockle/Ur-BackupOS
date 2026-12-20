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
	// First sign-in: password only, factor enrollment pending.
	first, err := s.ConsoleLogin(ctx, "justus", "correct horse battery", "", now)
	if err != nil || !first.NeedsFactor || first.Principal.Role != access.Administrator {
		t.Fatal("first login", first, err)
	}
	if p, err := s.AuthenticateIdentity(ctx, first.Credential, now); err != nil || p.ID != "justus" {
		t.Fatal("console credential must authenticate like a certificate", err)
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
	// Enrollment replaces the start password: a weak one or the same one is refused.
	if err := s.ConfirmConsoleFactor(ctx, first.Credential, code, "short", now); !errors.Is(err, ErrConsolePassword) {
		t.Fatal("weak new password accepted", err)
	}
	if err := s.ConfirmConsoleFactor(ctx, first.Credential, code, "correct horse battery", now); !errors.Is(err, ErrConsolePassword) {
		t.Fatal("start password kept", err)
	}
	if pending, err := s.ConsoleFactorPending(ctx, first.Credential); err != nil || !pending {
		t.Fatal("rejected enrollment changed the account", pending, err)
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
	if err != nil || ok.NeedsFactor {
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
	// Local reset lifts the lock and requires a new factor.
	if err := s.ResetConsoleAccount(ctx, "justus", "another long password", again); err != nil {
		t.Fatal(err)
	}
	reset, err := s.ConsoleLogin(ctx, "justus", "another long password", "", again)
	if err != nil || !reset.NeedsFactor {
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
