package state

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
	"ur-backupos/internal/agentwire"
)

func makeSchemaNine(t *testing.T, s *Store) {
	t.Helper()
	dropRestoreForLegacy(t, s.db)
	for _, q := range []string{"DROP TABLE execution_admissions", "PRAGMA user_version=9"} {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
}
func TestAdmissionMigrationCrashHelper(t *testing.T) {
	dir := os.Getenv("URBACKUPOS_TEST_ADMISSION_CRASH")
	if dir == "" {
		return
	}
	ctx := context.Background()
	s, err := openVersion(ctx, dir, false, 9)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = migrateAdmissionTx(ctx, tx); err != nil {
		t.Fatal(err)
	}
	if err = validateVersion(ctx, tx, 10); err != nil {
		t.Fatal(err)
	}
	os.Exit(0)
}
func TestAdmissionExplicitMigrationCrashAndUnknownLegacyStart(t *testing.T) {
	now := time.Date(2026, 10, 30, 2, 0, 0, 0, time.UTC)
	s, dir, oldClaim := admissionFixture(t, now)
	ctx := context.Background()
	makeSchemaNine(t, s)
	s.Close()
	if opened, err := Open(ctx, dir); err == nil {
		opened.Close()
		t.Fatal("implicit migration")
	}
	before, err := os.ReadFile(filepath.Join(dir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	limit, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(limit, exe, "-test.run=^TestAdmissionMigrationCrashHelper$")
	cmd.Env = append(os.Environ(), "URBACKUPOS_TEST_ADMISSION_CRASH="+dir)
	if data, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("migration crash helper %v %s", err, data)
	}
	after, err := os.ReadFile(filepath.Join(dir, "state.db"))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("uncommitted migration changed original database bytes", err)
	}
	old, err := openVersion(ctx, dir, false, 9)
	if err != nil {
		t.Fatal("uncommitted migration damaged schema nine", err)
	}
	var tables int
	if err = old.db.QueryRow("SELECT count(*) FROM sqlite_schema WHERE name='execution_admissions'").Scan(&tables); err != nil || tables != 0 {
		t.Fatal("uncommitted admission survived", err)
	}
	old.Close()
	backup := filepath.Join(t.TempDir(), "before-ten")
	if err = Migrate(ctx, dir, backup); err != nil {
		t.Fatal(err)
	}
	copy, err := openVersion(ctx, backup, false, 9)
	if err != nil {
		t.Fatal("missing verified schema-nine copy", err)
	}
	original, err := scanClaim(copy.db.QueryRowContext(ctx, "SELECT "+claimColumns+" FROM jobs j JOIN job_runs r ON r.job_id=j.id WHERE j.id=?", oldClaim.ID))
	copy.Close()
	if err != nil || original.ExecutionID != oldClaim.ExecutionID || original.Token != oldClaim.Token {
		t.Fatal("before-copy changed old claim", err)
	}
	current, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer current.Close()
	inv, err := current.Inventory(ctx)
	if err != nil || len(inv) != 1 || !inv[0].Reconciling || inv[0].StartBeforeKnown {
		t.Fatal("migration invented known start right", err)
	}
	c, err := current.ClaimNext(ctx, now, 2, time.Minute)
	if err != nil || !c.Reconciling || c.StartBeforeKnown {
		t.Fatal("legacy reconciliation rejected or activated", err)
	}
	if permitted, err := current.ExecutionPermitted(ctx, c, now, poolSample(now)); err != nil || permitted {
		t.Fatal("legacy execution admitted", err)
	}
	if err = current.Resolve(ctx, c, now, Outcome{JobID: c.ID, ExecutionID: c.ExecutionID, Status: Absent, Quiescent: true}); err != nil {
		t.Fatal(err)
	}
	next := now.Add(25 * time.Second)
	fresh, err := current.ClaimNextObserved(ctx, next, 2, time.Minute, poolSample(next))
	if err != nil || fresh.Reconciling || !fresh.StartBeforeKnown || fresh.ExecutionID == oldClaim.ExecutionID || fresh.StartBefore.IsZero() {
		t.Fatal("new safe admission unavailable", err)
	}
}

func TestAdmissionMigrationPreservesVaultRevocationAndV1Observation(t *testing.T) {
	f := newAgentSecretFixture(t)
	ctx := context.Background()
	now := time.Now().UTC()
	report, err := json.Marshal(agentwire.Status{ProtocolVersion: agentwire.Version, JobID: f.claim.ID, ExecutionID: f.claim.ExecutionID, Sequence: 1, Phase: "uploading"})
	if err != nil {
		t.Fatal(err)
	}
	if err = f.store.RecordAgentStatus(ctx, f.fingerprint, report, now); err != nil {
		t.Fatal(err)
	}
	if err = f.store.RevokeIdentity(ctx, f.binding.AgentID(), now); err != nil {
		t.Fatal(err)
	}
	var before []byte
	var payload, digest string
	if err = f.store.db.QueryRow("SELECT ciphertext FROM vault_versions WHERE secret_id=?", f.binding.SecretID()).Scan(&before); err != nil {
		t.Fatal(err)
	}
	if err = f.store.db.QueryRow("SELECT observation_json,observation_hash FROM agent_dispatches").Scan(&payload, &digest); err != nil {
		t.Fatal(err)
	}
	makeSchemaNine(t, f.store)
	if err = f.store.Close(); err != nil {
		t.Fatal(err)
	}
	if err = Migrate(ctx, f.directory, filepath.Join(t.TempDir(), "before-ten")); err != nil {
		t.Fatal(err)
	}
	current, err := Open(ctx, f.directory)
	if err != nil {
		t.Fatal(err)
	}
	defer current.Close()
	var after []byte
	var actualPayload, actualDigest string
	if err = current.db.QueryRow("SELECT ciphertext FROM vault_versions WHERE secret_id=?", f.binding.SecretID()).Scan(&after); err != nil || !bytes.Equal(before, after) {
		t.Fatal("migration changed encrypted vault version", err)
	}
	if err = current.db.QueryRow("SELECT observation_json,observation_hash FROM agent_dispatches").Scan(&actualPayload, &actualDigest); err != nil || actualPayload != payload || actualDigest != digest {
		t.Fatal("migration changed durable v1 observation", err)
	}
	if _, err = current.AuthenticateIdentity(ctx, f.fingerprint, now); err == nil {
		t.Fatal("migration revived revoked identity")
	}
}
