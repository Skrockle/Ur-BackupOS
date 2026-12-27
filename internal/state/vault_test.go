package state

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"filippo.io/age"

	"ur-backupos/internal/access"
	"ur-backupos/internal/secrets"
)

func vaultFixture(t *testing.T) (*Store, string, string) {
	t.Helper()
	s, dir := testStore(t)
	seed(t, s)
	keys := filepath.Join(t.TempDir(), "keys")
	if err := secrets.InitializeIdentity(keys); err != nil {
		t.Fatal(err)
	}
	if err := s.InitializeVault(context.Background(), LocalVaultCaller(), filepath.Join(keys, "recipient.txt")); err != nil {
		t.Fatal(err)
	}
	return s, dir, filepath.Join(keys, "identity.txt")
}

func secretSpec() VaultSecret {
	return VaultSecret{ID: "nas-password", SourceID: "nas-1", RepositoryID: "local-1", Purpose: "restic-password"}
}

func TestVaultJobActorRequiresCurrentProtectedClaim(t *testing.T) {
	for _, tc := range []struct {
		name    string
		alter   func(*testing.T, *Store, *Claim)
		allowed bool
	}{
		{name: "current", allowed: true},
		{name: "forged token", alter: func(t *testing.T, _ *Store, c *Claim) { c.Token = strings.Repeat("a", 32) }},
		{name: "expired", alter: func(t *testing.T, s *Store, c *Claim) {
			if _, err := s.db.Exec("UPDATE job_runs SET lease_until=? WHERE job_id=?", time.Now().Add(-time.Second).UnixNano(), c.ID); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "missing lock", alter: func(t *testing.T, s *Store, c *Claim) {
			if _, err := s.db.Exec("DELETE FROM job_locks WHERE job_id=?", c.ID); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, _ := vaultFixture(t)
			defer s.Close()
			claim := mustClaim(t, s, time.Now().UTC())
			if tc.alter != nil {
				tc.alter(t, s, &claim)
			}
			called := false
			err := s.vaultOperation(context.Background(), VaultCaller{job: &claim}, "secret.released", "nas-password", func(context.Context, *sql.Tx, access.Principal) error { called = true; return nil })
			if (err == nil) != tc.allowed || called != tc.allowed {
				t.Fatalf("allowed=%v, callback=%v, err=%v", tc.allowed, called, err)
			}
			var accepted int
			if err := s.db.QueryRow("SELECT accepted FROM vault_events WHERE action='secret.released' ORDER BY seq DESC LIMIT 1").Scan(&accepted); err != nil || (accepted == 1) != tc.allowed {
				t.Fatalf("audit accepted=%d, err=%v", accepted, err)
			}
		})
	}
}

func TestVaultJobClaimRecheckedAfterOperation(t *testing.T) {
	for _, scenario := range []string{"valid", "lease expires", "lock removed"} {
		t.Run(scenario, func(t *testing.T) {
			s, _, _ := vaultFixture(t)
			defer s.Close()
			ctx := context.Background()
			claim := mustClaim(t, s, time.Now().UTC())
			called := false
			err := s.vaultOperation(ctx, VaultCaller{job: &claim}, "secret.released", "nas-password", func(ctx context.Context, tx *sql.Tx, _ access.Principal) error {
				called = true
				switch scenario {
				case "lease expires":
					expiry := time.Now().Add(200 * time.Millisecond)
					if _, err := tx.ExecContext(ctx, "UPDATE job_runs SET lease_until=? WHERE job_id=?", expiry.UnixNano(), claim.ID); err != nil {
						return err
					}
					time.Sleep(time.Until(expiry) + 10*time.Millisecond)
				case "lock removed":
					_, err := tx.ExecContext(ctx, "DELETE FROM job_locks WHERE job_id=?", claim.ID)
					return err
				}
				return nil
			})
			wantSuccess := scenario == "valid"
			if !called || (err == nil) != wantSuccess {
				t.Fatalf("callback=%v success=%v err=%v", called, wantSuccess, err)
			}
			var accepted, locks int
			if err := s.db.QueryRow("SELECT accepted FROM vault_events WHERE action='secret.released' ORDER BY seq DESC LIMIT 1").Scan(&accepted); err != nil || (accepted == 1) != wantSuccess {
				t.Fatalf("audit accepted=%d, err=%v", accepted, err)
			}
			if err := s.db.QueryRow("SELECT count(*) FROM job_locks WHERE job_id=?", claim.ID).Scan(&locks); err != nil || locks == 0 {
				t.Fatalf("locks not preserved after decision: %d, %v", locks, err)
			}
		})
	}
}

func TestVaultManagedUserRecheckedAfterOperation(t *testing.T) {
	for _, scenario := range []string{"valid", "expired", "revoked", "role changed", "scope removed", "scope substituted"} {
		t.Run(scenario, func(t *testing.T) {
			s, _, _ := vaultFixture(t)
			defer s.Close()
			ctx := context.Background()
			if err := s.CreateTarget(ctx, Target{ID: "local-2", Kind: "local"}); err != nil {
				t.Fatal(err)
			}
			now := time.Now().UTC()
			credential := testCredential(t, 999, now)
			principal := access.Principal{ID: "operator-1", Role: access.BackupOperator, SourceIDs: []string{"nas-1"}, RepositoryIDs: []string{"local-1"}}
			token, err := s.InviteIdentity(ctx, principal, credential, now)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = s.EnrollIdentity(ctx, token, credential, now); err != nil {
				t.Fatal(err)
			}
			called := false
			caller := VaultCaller{Principal: principal, Fingerprint: credential.Fingerprint()}
			err = s.vaultOperation(ctx, caller, "secret.stored", "nas-password", func(ctx context.Context, tx *sql.Tx, p access.Principal) error {
				called = true
				switch scenario {
				case "expired":
					until := time.Now().Unix() + 1
					if _, err := tx.ExecContext(ctx, "UPDATE identity_credentials SET not_after=? WHERE fingerprint=?", until, credential.Fingerprint()); err != nil {
						return err
					}
					time.Sleep(time.Until(time.Unix(until, 0)) + 10*time.Millisecond)
				case "revoked":
					_, err := tx.ExecContext(ctx, "UPDATE identity_credentials SET revoked_at=? WHERE fingerprint=?", time.Now().Unix(), credential.Fingerprint())
					return err
				case "role changed":
					_, err := tx.ExecContext(ctx, "UPDATE identities SET role=? WHERE id=?", access.Auditor, principal.ID)
					return err
				case "scope removed":
					_, err := tx.ExecContext(ctx, "DELETE FROM identity_repositories WHERE identity_id=?", principal.ID)
					return err
				case "scope substituted":
					p.RepositoryIDs[0] = "local-2"
					_, err := tx.ExecContext(ctx, "UPDATE identity_repositories SET repository_id=? WHERE identity_id=?", "local-2", principal.ID)
					return err
				}
				return nil
			})
			wantSuccess := scenario == "valid"
			if !called || (err == nil) != wantSuccess {
				t.Fatalf("callback=%v success=%v err=%v", called, wantSuccess, err)
			}
			var accepted int
			if err := s.db.QueryRow("SELECT accepted FROM vault_events WHERE action='secret.stored' ORDER BY seq DESC LIMIT 1").Scan(&accepted); err != nil || (accepted == 1) != wantSuccess {
				t.Fatalf("audit accepted=%d err=%v", accepted, err)
			}
			actual, err := s.AuthenticateIdentity(ctx, credential.Fingerprint(), time.Now().UTC())
			if err != nil || !samePrincipal(actual, principal) {
				t.Fatalf("identity mutation escaped rollback: %v", err)
			}
		})
	}
}

func TestVaultJobCancellationAndAuditFailureRollBack(t *testing.T) {
	for _, scenario := range []string{"cancel before", "cancel during", "audit failure"} {
		t.Run(scenario, func(t *testing.T) {
			s, _, key := vaultFixture(t)
			defer s.Close()
			ctx := context.Background()
			claim := mustClaim(t, s, time.Now().UTC())
			if err := s.PutVaultSecret(ctx, LocalVaultCaller(), secretSpec(), 0, []byte("synthetic-cancellation-marker")); err != nil {
				t.Fatal(err)
			}
			var before int
			if err := s.db.QueryRow("SELECT count(*) FROM vault_events").Scan(&before); err != nil {
				t.Fatal(err)
			}
			if scenario == "audit failure" {
				if _, err := s.db.Exec(`CREATE TRIGGER reject_test_vault_event BEFORE INSERT ON vault_events BEGIN SELECT RAISE(ABORT, 'synthetic audit failure'); END`); err != nil {
					t.Fatal(err)
				}
			}
			operationCtx, cancel := context.WithCancel(ctx)
			defer cancel()
			if scenario == "cancel before" {
				cancel()
			}
			called := false
			err := s.vaultOperation(operationCtx, VaultCaller{job: &claim}, "secret.released", "nas-password", func(ctx context.Context, tx *sql.Tx, _ access.Principal) error {
				called = true
				if _, err := tx.ExecContext(ctx, "INSERT INTO sources(id,kind) VALUES(?,?)", "uncommitted-source", "linux"); err != nil {
					return err
				}
				if scenario == "cancel during" {
					cancel()
				}
				return nil
			})
			if err == nil || called != (scenario != "cancel before") {
				t.Fatalf("callback=%v error=%v", called, err)
			}
			var after, inserted int
			if err := s.db.QueryRow("SELECT count(*) FROM vault_events").Scan(&after); err != nil || after != before {
				t.Fatalf("audit changed after failed transaction: %d -> %d, %v", before, after, err)
			}
			if err := s.db.QueryRow("SELECT count(*) FROM sources WHERE id='uncommitted-source'").Scan(&inserted); err != nil || inserted != 0 {
				t.Fatalf("partial transaction survived: %d, %v", inserted, err)
			}
			if _, err := s.InspectClaim(ctx, claim, time.Now().UTC()); err != nil {
				t.Fatalf("failure changed protected claim: %v", err)
			}
			if scenario == "cancel before" || scenario == "audit failure" {
				consumed := false
				if err := s.UseJobSecret(operationCtx, claim, VaultReference{ID: "nas-password", Version: 1}, key, func(io.Reader) error { consumed = true; return nil }); err == nil || consumed {
					t.Fatal("failed operation released secret")
				}
			}
		})
	}
}

func TestVaultVersionsAuditAndJobBinding(t *testing.T) {
	s, dir, key := vaultFixture(t)
	defer s.Close()
	ctx := context.Background()
	owner := LocalVaultCaller()
	marker := []byte("synthetic-vault-secret-marker")
	if err := s.PutVaultSecret(ctx, owner, secretSpec(), 0, marker); err != nil {
		t.Fatal(err)
	}
	if err := s.PutVaultSecret(ctx, owner, secretSpec(), 0, []byte("stale")); err == nil {
		t.Fatal("lost-update overwrite")
	}
	if err := s.PutVaultSecret(ctx, owner, secretSpec(), 1, []byte("synthetic-rotated")); err != nil {
		t.Fatal(err)
	}
	list, err := s.ListVault(ctx, owner)
	if err != nil || len(list) != 1 || list[0].Version != 2 {
		t.Fatal("metadata", err)
	}
	claim := mustClaim(t, s, time.Now().UTC())
	for version, want := range map[int]string{1: string(marker), 2: "synthetic-rotated"} {
		var got []byte
		err := s.UseJobSecret(ctx, claim, VaultReference{ID: "nas-password", Version: version}, key, func(r io.Reader) error { var e error; got, e = io.ReadAll(r); return e })
		if err != nil || string(got) != want {
			t.Fatal("job release", err)
		}
	}
	forged := claim
	forged.Token = strings.Repeat("a", 32)
	called := false
	if err := s.UseJobSecret(ctx, forged, VaultReference{ID: "nas-password", Version: 1}, key, func(io.Reader) error { called = true; return nil }); err == nil || called {
		t.Fatal("forged job released secret")
	}
	audit, err := s.VaultAudit(ctx, owner)
	if err != nil || len(audit) < 6 {
		t.Fatal("audit", err)
	}
	for _, event := range audit {
		if strings.Contains(event.Subject, string(marker)) {
			t.Fatal("secret in audit")
		}
	}
	backup := filepath.Join(t.TempDir(), "backup")
	if err := s.Backup(ctx, backup); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(backup, "state.db"))
	if err != nil || bytes.Contains(data, marker) || bytes.Contains(data, []byte("AGE-SECRET-KEY")) {
		t.Fatal("plaintext in SQLite backup", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if err := reopened.UseJobSecret(ctx, claim, VaultReference{ID: "nas-password", Version: 1}, key, func(io.Reader) error { return nil }); err == nil {
		t.Fatal("pre-restart claim released secret")
	}
}

func TestVaultRolesRevocationCASAndTampering(t *testing.T) {
	s, _, key := vaultFixture(t)
	defer s.Close()
	ctx := context.Background()
	owner := LocalVaultCaller()
	if err := s.PutVaultSecret(ctx, owner, secretSpec(), 0, []byte("synthetic-original")); err != nil {
		t.Fatal(err)
	}
	for _, role := range []access.Role{access.BackupOperator, access.Auditor, access.Agent, access.Scraper, access.DevelopmentStatus} {
		p := access.Principal{ID: "actor", Role: role}
		if role == access.BackupOperator || role == access.Auditor || role == access.Agent {
			p.SourceIDs = []string{"nas-1"}
			p.RepositoryIDs = []string{"local-1"}
		}
		caller := VaultCaller{Principal: p, Fingerprint: strings.Repeat("a", 64), Bootstrap: true}
		if err := s.PutVaultSecret(ctx, caller, secretSpec(), 1, []byte("unauthorized")); err == nil {
			t.Fatal("role managed vault", role)
		}
	}
	now := time.Now().UTC()
	cert := testCredential(t, 77, now)
	admin := access.Principal{ID: "vault-admin", Role: access.Administrator}
	token, err := s.InviteIdentity(ctx, admin, cert, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.EnrollIdentity(ctx, token, cert, now); err != nil {
		t.Fatal(err)
	}
	caller := VaultCaller{Principal: admin, Fingerprint: cert.Fingerprint()}
	if err := s.RevokeIdentity(ctx, admin.ID, now); err != nil {
		t.Fatal(err)
	}
	if err := s.PutVaultSecret(ctx, caller, secretSpec(), 1, []byte("revoked")); err == nil {
		t.Fatal("revoked admin changed vault")
	}
	var wg sync.WaitGroup
	results := make(chan error, 12)
	for i := 0; i < 12; i++ {
		wg.Go(func() { results <- s.PutVaultSecret(ctx, owner, secretSpec(), 1, []byte("synthetic-next")) })
	}
	wg.Wait()
	close(results)
	success := 0
	for err := range results {
		if err == nil {
			success++
		}
	}
	if success != 1 {
		t.Fatal("parallel rotations", success)
	}
	claim := mustClaim(t, s, time.Now().UTC())
	called := false
	// Move a valid ciphertext to another version: the encrypted metadata must bind it.
	if _, err := s.db.Exec("UPDATE vault_versions SET ciphertext=(SELECT ciphertext FROM vault_versions WHERE secret_id='nas-password' AND version=1) WHERE secret_id='nas-password' AND version=2"); err != nil {
		t.Fatal(err)
	}
	if err := s.UseJobSecret(ctx, claim, VaultReference{ID: "nas-password", Version: 2}, key, func(io.Reader) error { called = true; return nil }); err == nil || called {
		t.Fatal("swapped ciphertext released")
	}
	if _, err := s.db.Exec("DELETE FROM job_locks WHERE resource='source:nas-1'"); err != nil {
		t.Fatal(err)
	}
	if err := s.UseJobSecret(ctx, claim, VaultReference{ID: "nas-password", Version: 1}, key, func(io.Reader) error { called = true; return nil }); err == nil || called {
		t.Fatal("missing resource lock released secret")
	}
}

func TestVaultMasterKeyRotationAndPipeHelper(t *testing.T) {
	if os.Getenv("URBACKUPOS_TEST_SECRET_PIPE") == "1" {
		data, err := io.ReadAll(io.LimitReader(os.Stdin, MaxSecretBytes+1))
		if err != nil || !bytes.Equal(data, []byte("synthetic-pipe-marker")) {
			os.Exit(2)
		}
		_, _ = io.WriteString(os.Stdout, "accepted")
		return
	}
	s, _, oldKey := vaultFixture(t)
	defer s.Close()
	ctx := context.Background()
	owner := LocalVaultCaller()
	if err := s.PutVaultSecret(ctx, owner, secretSpec(), 0, []byte("synthetic-pipe-marker")); err != nil {
		t.Fatal(err)
	}
	keys := filepath.Join(t.TempDir(), "next-key")
	if err := secrets.InitializeIdentity(keys); err != nil {
		t.Fatal(err)
	}
	if err := s.RekeyVault(ctx, owner, oldKey, filepath.Join(keys, "recipient.txt")); err != nil {
		t.Fatal(err)
	}
	claim := mustClaim(t, s, time.Now().UTC())
	ref := VaultReference{ID: "nas-password", Version: 1}
	called := false
	if err := s.UseJobSecret(ctx, claim, ref, oldKey, func(io.Reader) error { called = true; return nil }); err == nil || called {
		t.Fatal("old key decrypts new wrapping")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	helperCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	command := exec.CommandContext(helperCtx, exe, "-test.run=^TestVaultMasterKeyRotationAndPipeHelper$")
	command.Env = append(os.Environ(), "URBACKUPOS_TEST_SECRET_PIPE=1")
	if err := s.UseJobSecret(ctx, claim, ref, filepath.Join(keys, "identity.txt"), func(r io.Reader) error {
		command.Stdin = r
		output, err := command.Output()
		if err != nil {
			return err
		}
		if !bytes.Contains(output, []byte("accepted")) {
			return io.ErrUnexpectedEOF
		}
		return nil
	}); err != nil {
		t.Fatal("native private pipe handoff", err)
	}
	if err := s.UseJobSecret(ctx, claim, ref, filepath.Join(keys, "identity.txt"), func(io.Reader) error { return errors.New("synthetic-pipe-marker") }); err == nil || strings.Contains(err.Error(), "synthetic-pipe-marker") {
		t.Fatal("consumer error leaked secret")
	}
	inventory, err := s.Inventory(ctx)
	if err != nil || len(inventory) != 1 || inventory[0].State != "running" {
		t.Fatal("consumer confused with backend completion", err)
	}
}

func TestVaultFullAuditBlocksWritesAndReleaseButRemainsReadable(t *testing.T) {
	lowLedgers(t)
	s, _, key := vaultFixture(t)
	defer s.Close()
	ctx := context.Background()
	owner := LocalVaultCaller()
	if err := s.PutVaultSecret(ctx, owner, secretSpec(), 0, []byte("synthetic-full-audit-marker")); err != nil {
		t.Fatal(err)
	}
	claim := mustClaim(t, s, time.Now().UTC())
	if _, err := s.db.Exec(`WITH RECURSIVE n(v) AS (SELECT 1 UNION ALL SELECT v+1 FROM n WHERE v<8192-(SELECT count(*) FROM vault_events)) INSERT INTO vault_events(occurred,actor,subject,job_id,action,accepted) SELECT 1000000000,'local-admin','','','metadata.read',1 FROM n`); err != nil {
		t.Fatal(err)
	}
	called := false
	if err := s.UseJobSecret(ctx, claim, VaultReference{ID: "nas-password", Version: 1}, key, func(io.Reader) error { called = true; return nil }); err == nil || called {
		t.Fatal("unaudited secret released")
	}
	if err := s.PutVaultSecret(ctx, owner, secretSpec(), 1, []byte("uncommitted")); err == nil {
		t.Fatal("write without audit")
	}
	var version int
	if err := s.db.QueryRow("SELECT current_version FROM vault_secrets WHERE id='nas-password'").Scan(&version); err != nil || version != 1 {
		t.Fatal("partial write survived audit rollback", err)
	}
	audit, err := s.VaultAudit(ctx, owner)
	if err != nil || len(audit) != int(maxVaultEvents) {
		t.Fatal("full audit is inaccessible", err)
	}
}

func TestVaultScopedMetadataForeignSecretAndRekeyRollback(t *testing.T) {
	s, _, key := vaultFixture(t)
	defer s.Close()
	ctx := context.Background()
	owner := LocalVaultCaller()
	if err := s.PutVaultSecret(ctx, owner, secretSpec(), 0, []byte("synthetic-one")); err != nil {
		t.Fatal(err)
	}
	if err := s.PutVaultSecret(ctx, owner, secretSpec(), 1, []byte("synthetic-two")); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateSource(ctx, Source{ID: "other", Kind: "linux"}); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateTarget(ctx, Target{ID: "foreign", Kind: "local"}); err != nil {
		t.Fatal(err)
	}
	foreign := VaultSecret{ID: "foreign-password", SourceID: "other", RepositoryID: "foreign", Purpose: "restic-password"}
	if err := s.PutVaultSecret(ctx, owner, foreign, 0, []byte("synthetic-foreign")); err != nil {
		t.Fatal(err)
	}
	for _, role := range []access.Role{access.Auditor, access.BackupOperator} {
		caller := VaultCaller{Principal: access.Principal{ID: "scoped", Role: role, SourceIDs: []string{"nas-1"}, RepositoryIDs: []string{"local-1"}}, Bootstrap: true, Fingerprint: strings.Repeat("b", 64)}
		metadata, err := s.ListVault(ctx, caller)
		if err != nil || len(metadata) != 1 || metadata[0].ID != secretSpec().ID {
			t.Fatal("foreign metadata exposed", err)
		}
	}
	claim := mustClaim(t, s, time.Now().UTC())
	called := false
	if err := s.UseJobSecret(ctx, claim, VaultReference{ID: foreign.ID, Version: 1}, key, func(io.Reader) error { called = true; return nil }); err == nil || called {
		t.Fatal("foreign repository secret released")
	}
	var before []byte
	if err := s.db.QueryRow("SELECT ciphertext FROM vault_versions WHERE secret_id='nas-password' AND version=1").Scan(&before); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("UPDATE vault_versions SET ciphertext=? WHERE secret_id='nas-password' AND version=2", []byte("corrupt")); err != nil {
		t.Fatal(err)
	}
	keys := filepath.Join(t.TempDir(), "new-key")
	if err := secrets.InitializeIdentity(keys); err != nil {
		t.Fatal(err)
	}
	if err := s.RekeyVault(ctx, owner, key, filepath.Join(keys, "recipient.txt")); err == nil {
		t.Fatal("partial rekey accepted")
	}
	var after []byte
	if err := s.db.QueryRow("SELECT ciphertext FROM vault_versions WHERE secret_id='nas-password' AND version=1").Scan(&after); err != nil || !bytes.Equal(before, after) {
		t.Fatal("partial rekey survived rollback", err)
	}
	identity, err := secrets.ReadIdentity(key)
	if err != nil {
		t.Fatal(err)
	}
	var current string
	if err := s.db.QueryRow("SELECT recipient FROM vault_config").Scan(&current); err != nil {
		t.Fatal(err)
	}
	private, err := age.ParseX25519Identity(identity)
	if err != nil || private.Recipient().String() != current {
		t.Fatal("failed rekey changed recipient", err)
	}
	if _, err := s.db.Exec("UPDATE vault_events SET actor='invalid/actor' WHERE seq=1"); err != nil {
		t.Fatal(err)
	}
	if audit, err := s.VaultAudit(ctx, owner); err == nil || audit != nil {
		t.Fatal("untrusted stored audit text escaped validation")
	}
}

// The local adapter owner releases one vault secret without a job claim: the
// opaque value flows exclusively through the vault under the local owner's
// authority, absent versions and foreign secrets fail closed.
func TestUseOwnerSecretReleasesVaultValue(t *testing.T) {
	s, _, key := vaultFixture(t)
	defer s.Close()
	ctx := context.Background()
	owner := LocalVaultCaller()
	marker := []byte("synthetic-owner-secret-marker")
	if err := s.PutVaultSecret(ctx, owner, secretSpec(), 0, marker); err != nil {
		t.Fatal(err)
	}
	var got []byte
	if err := s.UseOwnerSecret(ctx, VaultReference{ID: "nas-password", Version: 1}, key, func(r io.Reader) error { var e error; got, e = io.ReadAll(r); return e }); err != nil || string(got) != string(marker) {
		t.Fatal("owner release", err)
	}
	called := false
	if err := s.UseOwnerSecret(ctx, VaultReference{ID: "nas-password", Version: 3}, key, func(io.Reader) error { called = true; return nil }); err == nil || called {
		t.Fatal("absent version released secret")
	}
	if err := s.UseOwnerSecret(ctx, VaultReference{ID: "absent-owner-secret", Version: 1}, key, func(io.Reader) error { called = true; return nil }); err == nil || called {
		t.Fatal("absent secret released")
	}
}
