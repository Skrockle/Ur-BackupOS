package state

import (
	"context"
	"testing"
	"time"

	"ur-backupos/internal/access"
)

const agentLifetime = access.MaxAgentLifetime - time.Minute

func TestOnlyComputersHoldLongCertificates(t *testing.T) {
	s, dir := testStore(t)
	seed(t, s)
	ctx, now := context.Background(), time.Now().UTC()
	long := testCredentialFor(t, 2, now, agentLifetime)
	for _, role := range []access.Role{access.Administrator, access.BackupOperator, access.Auditor} {
		p := access.Principal{ID: "person", Role: role}
		if role != access.Administrator {
			p.SourceIDs, p.RepositoryIDs = []string{"nas-1"}, []string{"local-1"}
		}
		if _, err := s.InviteIdentity(ctx, p, long, now); err == nil {
			t.Fatal("long certificate for", role)
		}
	}
	short := testCredential(t, 3, now)
	token, err := s.InviteIdentity(ctx, access.Principal{ID: "chef", Role: access.Administrator}, short, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.EnrollIdentity(ctx, token, short, now); err != nil {
		t.Fatal(err)
	}
	if _, err = s.BeginRotation(ctx, short.Fingerprint(), long, now); err == nil {
		t.Fatal("administrator rotated to a long certificate")
	}
	if token, err = s.InviteIdentity(ctx, agentPrincipal(), long, now); err != nil {
		t.Fatal(err)
	}
	if _, err = s.EnrollIdentity(ctx, token, long, now); err != nil {
		t.Fatal(err)
	}
	if n, err := s.AgentCredentialsExpiring(ctx, now.Add(27*24*time.Hour)); err != nil || n != 0 {
		t.Fatal("warned too early", n, err)
	}
	if n, err := s.AgentCredentialsExpiring(ctx, now.Add(28*24*time.Hour)); err != nil || n != 1 {
		t.Fatal("no warning", n, err)
	}
	// Switched off for 29 days: still welcome. One more: not.
	if _, err = s.AuthenticateIdentity(ctx, long.Fingerprint(), now.Add(29*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err = s.AuthenticateIdentity(ctx, long.Fingerprint(), now.Add(30*24*time.Hour)); err == nil {
		t.Fatal("expired certificate accepted")
	}
	s.Close()
	if s, err = Open(ctx, dir); err != nil {
		t.Fatal(err)
	}
	// The state itself refuses what no way in would have accepted.
	if _, err = s.db.Exec("UPDATE identity_credentials SET not_after=not_before+? WHERE identity_id='chef'", int64(agentLifetime/time.Second)); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if s, err = Open(ctx, dir); err == nil {
		s.Close()
		t.Fatal("long certificate of an administrator accepted")
	}
}

func TestRevocationEndsRunningWorkAndRenewal(t *testing.T) {
	s, _ := testStore(t)
	seed(t, s)
	defer s.Close()
	ctx, now := context.Background(), time.Now().UTC()
	first, second, third := testCredentialFor(t, 2, now, agentLifetime), testCredentialFor(t, 3, now, agentLifetime), testCredentialFor(t, 4, now, agentLifetime)
	token, err := s.InviteIdentity(ctx, agentPrincipal(), first, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.EnrollIdentity(ctx, token, first, now); err != nil {
		t.Fatal(err)
	}
	// A renewal is open when the revocation comes.
	if token, err = s.BeginRotation(ctx, first.Fingerprint(), second, now); err != nil {
		t.Fatal(err)
	}
	work, stop := s.UntilRevoked(ctx, "agent-1")
	defer stop()
	other, stopOther := s.UntilRevoked(ctx, "agent-2")
	defer stopOther()
	if err = s.RevokeIdentity(ctx, "agent-1", now); err != nil {
		t.Fatal(err)
	}
	if context.Cause(work) != ErrRevoked || other.Err() != nil {
		t.Fatal("running work", context.Cause(work), other.Err())
	}
	if _, err = s.EnrollIdentity(ctx, token, second, now); err == nil {
		t.Fatal("open renewal completed after the revocation")
	}
	if _, err = s.BeginRotation(ctx, first.Fingerprint(), third, now); err == nil {
		t.Fatal("revoked computer renews")
	}
	for _, c := range []access.Certificate{first, second, third} {
		if _, err = s.AuthenticateIdentity(ctx, c.Fingerprint(), now); err == nil {
			t.Fatal("revoked computer accepted")
		}
	}
	stop()
	stopOther()
	if len(s.watching) != 0 {
		t.Fatal("watches left", len(s.watching))
	}
}

// Ten years are behind eight computers; a ninth renews every day of the year
// that follows (a month with the race detector). Nothing is full and no certificate from before works again.
func TestDailyRenewalAfterTenYears(t *testing.T) {
	s, dir := testStore(t)
	seed(t, s)
	ctx, now := context.Background(), time.Now().UTC().Truncate(time.Second)
	fillYears(t, s, volumeYears, now)
	if _, err := s.db.Exec("PRAGMA synchronous=OFF"); err != nil {
		t.Fatal(err)
	}
	cert := testCredentialFor(t, 2, now, agentLifetime)
	token, err := s.InviteIdentity(ctx, agentPrincipal(), cert, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.EnrollIdentity(ctx, token, cert, now); err != nil {
		t.Fatal(err)
	}
	var old []string
	days := 365
	if volumeYears < 10 {
		days = 30
	}
	for day := 1; day <= days; day++ {
		at := now.Add(time.Duration(day) * 24 * time.Hour)
		next := testCredentialFor(t, int64(day+2), at, agentLifetime)
		if token, err = s.BeginRotation(ctx, cert.Fingerprint(), next, at); err != nil {
			t.Fatal("day", day, err)
		}
		if _, err = s.EnrollIdentity(ctx, token, next, at); err != nil {
			t.Fatal("day", day, err)
		}
		old, cert = append(old, cert.Fingerprint()), next
	}
	end := now.Add(time.Duration(days) * 24 * time.Hour)
	for _, fp := range old {
		if _, err = s.AuthenticateIdentity(ctx, fp, end); err == nil {
			t.Fatal("replaced certificate works again")
		}
	}
	use, err := s.LedgerUsage(ctx, end)
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range use {
		if u.Warn() {
			t.Error("nearly full", u.Name, u.Percent())
		}
	}
	s.Close()
	if s, err = Open(ctx, dir); err != nil {
		t.Fatal(err)
	}
	s.Close()
}
