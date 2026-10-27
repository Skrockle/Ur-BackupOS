package state

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"ur-backupos/internal/access"
)

func schemaThreeState(t *testing.T) (string, Claim, string) {
	t.Helper()
	s, dir := testStore(t)
	seed(t, s)
	now := time.Now().UTC()
	claim := mustClaim(t, s, now)
	cert := testCredential(t, 81, now)
	p := access.Principal{ID: "revoked-agent", Role: access.Agent, SourceIDs: []string{"nas-1"}, RepositoryIDs: []string{"local-1"}}
	token, err := s.InviteIdentity(context.Background(), p, cert, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.EnrollIdentity(context.Background(), token, cert, now); err != nil {
		t.Fatal(err)
	}
	if err = s.RevokeIdentity(context.Background(), p.ID, now); err != nil {
		t.Fatal(err)
	}
	dropAuditTables(t, s.db)
	for i := len(vaultTables) - 1; i >= 0; i-- {
		if _, err = s.db.Exec("DROP TABLE " + vaultTables[i]); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = s.db.Exec("PRAGMA user_version=3"); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	return dir, claim, cert.Fingerprint()
}

func TestVaultMigrationPreservesRevocationJobsAndNativeBeforeCopy(t *testing.T) {
	dir, claim, fp := schemaThreeState(t)
	ctx := context.Background()
	before := filepath.Join(t.TempDir(), "before")
	if s, err := Open(ctx, dir); err == nil {
		s.Close()
		t.Fatal("implicit schema migration")
	}
	if err := Migrate(ctx, dir, before); err != nil {
		t.Fatal(err)
	}
	old, err := openVersion(ctx, before, false, 3)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := authenticateIdentity(ctx, old.db, fp, time.Now()); err == nil {
		t.Fatal("before copy lost revocation")
	}
	old.Close()
	current, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer current.Close()
	if _, err := current.AuthenticateIdentity(ctx, fp, time.Now()); err == nil {
		t.Fatal("migration revived credential")
	}
	next := mustClaim(t, current, time.Now().UTC())
	if !next.Reconciling || next.ExecutionID != claim.ExecutionID {
		t.Fatal("migration lost protected execution")
	}
}

func TestVaultMigrationCrashHelper(t *testing.T) {
	dir := os.Getenv("URBACKUPOS_TEST_VAULT_CRASH")
	if dir == "" {
		return
	}
	ctx := context.Background()
	s, err := openVersion(ctx, dir, false, 3)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = migrateVaultTx(ctx, tx); err != nil {
		t.Fatal(err)
	}
	if err = validateVersion(ctx, tx, 4); err != nil {
		t.Fatal(err)
	}
	os.Exit(0)
}

func TestVaultMigrationProcessLossRollsBackToThree(t *testing.T) {
	dir, _, _ := schemaThreeState(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, exe, "-test.run=^TestVaultMigrationCrashHelper$")
	command.Env = append(os.Environ(), "URBACKUPOS_TEST_VAULT_CRASH="+dir)
	if err = command.Run(); err != nil {
		t.Fatal("crash helper", err)
	}
	old, err := openVersion(ctx, dir, false, 3)
	if err != nil {
		t.Fatal("partial vault schema survived process loss", err)
	}
	old.Close()
	if err = Migrate(ctx, dir, filepath.Join(t.TempDir(), "resume")); err != nil {
		t.Fatal(err)
	}
}
