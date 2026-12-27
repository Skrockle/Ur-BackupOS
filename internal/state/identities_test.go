package state

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"math/big"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"ur-backupos/internal/access"
)

func testCredential(t *testing.T, serial int64, now time.Time) access.Certificate {
	return testCredentialFor(t, serial, now, time.Hour)
}

func testCredentialFor(t *testing.T, serial int64, now time.Time, lifetime time.Duration) access.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(2 * lifetime)}
	der, err := x509.CreateCertificate(rand.Reader, ca, ca, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	root, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	clientKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	leaf := &x509.Certificate{SerialNumber: big.NewInt(serial), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, NotBefore: now.Add(-time.Minute), NotAfter: now.Add(lifetime)}
	der, err = x509.CreateCertificate(rand.Reader, leaf, root, &clientKey.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err = x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(root)
	v, err := access.VerifyAgentCertificate(leaf, roots, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func agentPrincipal() access.Principal {
	return access.Principal{ID: "agent-1", Role: access.Agent, SourceIDs: []string{"nas-1"}, RepositoryIDs: []string{"local-1"}}
}

func TestPersistentEnrollmentRotationAndRevocation(t *testing.T) {
	s, dir := testStore(t)
	seed(t, s)
	ctx := context.Background()
	now := time.Now().UTC()
	first := testCredential(t, 2, now)
	second := testCredential(t, 3, now)
	token, err := s.InviteIdentity(ctx, agentPrincipal(), first, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.AuthenticateIdentity(ctx, first.Fingerprint(), now); err == nil {
		t.Fatal("pending certificate trusted")
	}
	if _, err = s.EnrollIdentity(ctx, token, second, now); err == nil {
		t.Fatal("token not pinned to certificate")
	}
	p, err := s.EnrollIdentity(ctx, token, first, now)
	if err != nil || p.ID != "agent-1" {
		t.Fatal("enrollment", err)
	}
	if _, err = s.EnrollIdentity(ctx, token, first, now); err == nil {
		t.Fatal("token replay")
	}
	rotate, err := s.BeginRotation(ctx, first.Fingerprint(), second, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.AuthenticateIdentity(ctx, first.Fingerprint(), now); err != nil {
		t.Fatal("preparation revoked old certificate", err)
	}
	if _, err = s.EnrollIdentity(ctx, rotate, second, now); err != nil {
		t.Fatal(err)
	}
	if _, err = s.AuthenticateIdentity(ctx, first.Fingerprint(), now); err == nil {
		t.Fatal("old certificate remains trusted")
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err = s.AuthenticateIdentity(ctx, second.Fingerprint(), now); err != nil {
		t.Fatal("rotation lost on restart", err)
	}
	if err = s.RevokeIdentity(ctx, "agent-1", now); err != nil {
		t.Fatal(err)
	}
	if _, err = s.AuthenticateIdentity(ctx, second.Fingerprint(), now); err == nil {
		t.Fatal("revoked identity trusted")
	}
	if _, err = s.BeginRotation(ctx, second.Fingerprint(), first, now); err == nil {
		t.Fatal("revocation bypassed by rotation")
	}
	audit, err := s.IdentityAudit(ctx)
	if err != nil || len(audit.Events) != 5 || len(audit.Revocations) != 1 || audit.Denied != 2 {
		t.Fatalf("unexpected audit totals: %d/%d/%d %v", len(audit.Events), len(audit.Revocations), audit.Denied, err)
	}
	backup := filepath.Join(t.TempDir(), "backup")
	if err = s.Backup(ctx, backup); err != nil {
		t.Fatal(err)
	}
	copied, err := Open(ctx, backup)
	if err != nil {
		t.Fatal(err)
	}
	defer copied.Close()
	if _, err = copied.AuthenticateIdentity(ctx, second.Fingerprint(), now); err == nil {
		t.Fatal("backup lost revocation")
	}
}

func TestEnrollmentOneWinnerExpiryAndNoRawTokenPersistence(t *testing.T) {
	s, _ := testStore(t)
	seed(t, s)
	ctx := context.Background()
	now := time.Now().UTC()
	cert := testCredential(t, 2, now)
	token, err := s.InviteIdentity(ctx, agentPrincipal(), cert, now)
	if err != nil {
		t.Fatal(err)
	}
	var successes atomic.Int32
	var workers sync.WaitGroup
	for n := 0; n < 12; n++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			if _, err := s.EnrollIdentity(ctx, token, cert, now); err == nil {
				successes.Add(1)
			}
		}()
	}
	workers.Wait()
	if successes.Load() != 1 {
		t.Fatal("multiple enrollments", successes.Load())
	}
	var stored string
	if err = s.db.QueryRow("SELECT token_hash FROM identity_invitations").Scan(&stored); err != nil || strings.Contains(stored, token) {
		t.Fatal("raw token persisted")
	}
	other := agentPrincipal()
	other.ID = "duplicate-agent"
	if _, err = s.InviteIdentity(ctx, other, testCredential(t, 3, now), now); err == nil {
		t.Fatal("source/repository shared between agents")
	}
}

func TestExpiredInvitationAndFullAuditCannotRestoreOrPreventRevocation(t *testing.T) {
	s, _ := testStore(t)
	seed(t, s)
	ctx := context.Background()
	now := time.Now().UTC()
	cert := testCredential(t, 2, now)
	token, err := s.InviteIdentity(ctx, agentPrincipal(), cert, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.EnrollIdentity(ctx, token, cert, now.Add(11*time.Minute)); err == nil {
		t.Fatal("expired invitation accepted")
	}
	token, err = s.InviteIdentity(ctx, agentPrincipal(), cert, now.Add(12*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.EnrollIdentity(ctx, token, cert, now.Add(12*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`WITH RECURSIVE n(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM n WHERE x<8189) INSERT INTO identity_events(occurred,actor,subject,action) SELECT 1,'local-admin','agent-1','identity.invited' FROM n`); err != nil {
		t.Fatal(err)
	}
	if err = s.RevokeIdentity(ctx, "agent-1", now.Add(13*time.Minute)); err != nil {
		t.Fatal("full audit prevented revocation", err)
	}
	if _, err = s.AuthenticateIdentity(ctx, cert.Fingerprint(), now.Add(13*time.Minute)); err == nil {
		t.Fatal("revocation failed")
	}
}

func TestInvitationCannotOutlivePinnedCertificate(t *testing.T) {
	s, _ := testStore(t)
	seed(t, s)
	ctx := context.Background()
	now := time.Now().UTC()
	short := testCredential(t, 2, now.Add(-59*time.Minute))
	if _, err := s.InviteIdentity(ctx, agentPrincipal(), short, now); err != nil {
		t.Fatal(err)
	}
	var expires int64
	if err := s.db.QueryRow("SELECT expires FROM identity_invitations").Scan(&expires); err != nil {
		t.Fatal(err)
	}
	if expires > short.NotAfter().Unix() {
		t.Fatal("invitation outlives pinned certificate")
	}
	fresh := testCredential(t, 3, now)
	if _, err := s.InviteIdentity(ctx, agentPrincipal(), fresh, now.Add(2*time.Minute)); err != nil {
		t.Fatal("expired certificate kept registration slot reserved", err)
	}
}

func TestIdentityTransitionsRollbackWithAuditFailure(t *testing.T) {
	s, _ := testStore(t)
	seed(t, s)
	ctx := context.Background()
	now := time.Now().UTC()
	cert := testCredential(t, 2, now)
	token, err := s.InviteIdentity(ctx, agentPrincipal(), cert, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`CREATE TRIGGER test_identity_fault BEFORE INSERT ON identity_events BEGIN SELECT RAISE(ABORT,'synthetic audit fault'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err = s.EnrollIdentity(ctx, token, cert, now); err == nil {
		t.Fatal("audit failure hidden")
	}
	if _, err = s.AuthenticateIdentity(ctx, cert.Fingerprint(), now); err == nil {
		t.Fatal("enrollment escaped failed transaction")
	}
	var consumed int
	if err = s.db.QueryRow("SELECT consumed FROM identity_invitations").Scan(&consumed); err != nil || consumed != 0 {
		t.Fatal("failed enrollment consumed token")
	}
	if _, err = s.db.Exec("DROP TRIGGER test_identity_fault"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.EnrollIdentity(ctx, token, cert, now); err != nil {
		t.Fatal("token was not reusable after rollback", err)
	}
}

func TestManagedAdministratorRecheckedInsideRevocationTransaction(t *testing.T) {
	s, _ := testStore(t)
	seed(t, s)
	ctx := context.Background()
	now := time.Now().UTC()
	cert := testCredential(t, 2, now)
	token, err := s.InviteIdentity(ctx, agentPrincipal(), cert, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.EnrollIdentity(ctx, token, cert, now); err != nil {
		t.Fatal(err)
	}
	admin := access.Principal{ID: "administrator", Role: access.Administrator}
	adminCert := testCredential(t, 3, now)
	token, err = s.InviteIdentity(ctx, admin, adminCert, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.EnrollIdentity(ctx, token, adminCert, now); err != nil {
		t.Fatal(err)
	}
	if err = s.RevokeIdentity(ctx, admin.ID, now); err != nil {
		t.Fatal(err)
	}
	if err = s.RevokeIdentityAuthorized(ctx, "agent-1", admin, adminCert.Fingerprint(), false, now); err == nil {
		t.Fatal("revoked administrator retained mutation authority")
	}
	if _, err = s.AuthenticateIdentity(ctx, cert.Fingerprint(), now); err != nil {
		t.Fatal("unauthorized revocation changed target")
	}
}
