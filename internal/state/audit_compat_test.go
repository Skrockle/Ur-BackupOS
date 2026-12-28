package state

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/secrets"
)

func TestLegacyRecoveryArchiveUpgradesOnlyInsideNewIsolatedTarget(t *testing.T) {
	for _, version := range []int{4, 5, 6, 7, 8, 9, 10, 11, 12, 19, 20, 21, 22, 23, 24, 25, 26} {
		t.Run(strconv.Itoa(version), func(t *testing.T) { testLegacyRecoveryArchive(t, version) })
	}
}
func testLegacyRecoveryArchive(t *testing.T, version int) {
	source, dir, keyFile := vaultFixture(t)
	ctx := context.Background()
	if err := source.PutVaultSecret(ctx, LocalVaultCaller(), secretSpec(), 0, []byte("synthetic-legacy-four")); err != nil {
		t.Fatal(err)
	}
	if version >= 19 {
		makeRecentSchema(t, source, version)
	} else if version == 12 {
		makeSchemaTwelve(t, source)
	} else if version == 4 {
		dropAuditTables(t, source.db)
		if _, err := source.db.Exec("PRAGMA user_version=4"); err != nil {
			t.Fatal(err)
		}
	} else if version == 11 {
		makeSchemaEleven(t, source)
	} else if version == 10 {
		mustClaim(t, source, time.Now().UTC())
		makeSchemaTen(t, source)
	} else if version == 9 {
		mustClaim(t, source, time.Now().UTC())
		makeSchemaNine(t, source)
	} else if version == 8 {
		makeSchemaEight(t, source)
	} else if version == 7 {
		makeSchemaSeven(t, source)
	} else if version == 6 {
		makeSchemaSix(t, source)
	} else {
		makeSchemaFive(t, source)
	}
	if err := source.Close(); err != nil {
		t.Fatal(err)
	}
	database, err := privatefs.ReadPrivate(filepath.Join(dir, "state.db"), maxDatabaseBytes)
	if err != nil {
		t.Fatal(err)
	}
	identity, err := privatefs.ReadPrivate(keyFile, 128)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(identity)
	manifest, _ := json.Marshal(vaultManifest{Format: 1, Schema: version, ExportID: randomID()})
	var body bytes.Buffer
	defer func() { clear(body.Bytes()) }()
	writer := tar.NewWriter(&body)
	for _, entry := range []struct {
		name string
		data []byte
	}{{"manifest.json", manifest}, {"state.db", database}, {"vault-identity.txt", identity}} {
		if err = writer.WriteHeader(&tar.Header{Name: entry.name, Size: int64(len(entry.data)), Mode: 0600, Typeflag: tar.TypeReg, Format: tar.FormatUSTAR}); err != nil {
			t.Fatal(err)
		}
		if _, err = writer.Write(entry.data); err != nil {
			t.Fatal(err)
		}
	}
	if err = writer.Close(); err != nil {
		t.Fatal(err)
	}
	keys := filepath.Join(t.TempDir(), "recovery-key")
	if err = secrets.InitializeIdentity(keys); err != nil {
		t.Fatal(err)
	}
	recipient, err := secrets.ReadRecipient(filepath.Join(keys, "recipient.txt"))
	if err != nil {
		t.Fatal(err)
	}
	ciphertext, err := secrets.SealRecovery(body.Bytes(), recipient)
	if err != nil {
		t.Fatal(err)
	}
	bundle := filepath.Join(t.TempDir(), "archive")
	if err = privatefs.CreateBoundedBundle(bundle, "vault-recovery-v1", map[string][]byte{"recovery.age": ciphertext}, secrets.MaxRecoveryCiphertext); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "restored")
	if err = RestoreVaultRecovery(ctx, bundle, filepath.Join(keys, "identity.txt"), target, filepath.Join(t.TempDir(), "new-key")); err != nil {
		t.Fatal(err)
	}
	restored, err := Open(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	status, err := restored.AuditStatus(ctx)
	if err != nil || status.RestoreID == "" || status.Snapshot != snapshotHash(database) {
		t.Fatal("missing new recovery binding", err)
	}
	if version == 9 {
		inv, e := restored.Inventory(ctx)
		if e != nil || len(inv) != 1 || !inv[0].Reconciling || inv[0].StartBeforeKnown {
			t.Fatal("legacy recovery invented known start admission", e)
		}
	}
	pending, err := restored.VaultRecoveryPending(ctx)
	if err != nil || !pending {
		t.Fatal("legacy archive bypassed quarantine", err)
	}
	original, err := openVersion(ctx, dir, false, version)
	if err != nil {
		t.Fatal("original schema changed", err)
	}
	original.Close()
	actual, err := os.ReadFile(filepath.Join(dir, "state.db"))
	if err != nil || !bytes.Equal(database, actual) {
		t.Fatal("original database bytes changed", err)
	}
}
