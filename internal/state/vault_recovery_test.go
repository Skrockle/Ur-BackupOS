package state

import (
	"archive/tar"
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/secrets"
)

func makeRecoveryTar(t *testing.T, name string) []byte {
	t.Helper()
	var out bytes.Buffer
	w := tar.NewWriter(&out)
	if err := w.WriteHeader(&tar.Header{Name: name, Size: 1, Mode: 0600, Typeflag: tar.TypeReg, Format: tar.FormatUSTAR}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestVaultIndependentRecoveryAndPermanentGate(t *testing.T) {
	s, original, key := vaultFixture(t)
	ctx := context.Background()
	if err := s.PutVaultSecret(ctx, LocalVaultCaller(), secretSpec(), 0, []byte("synthetic-recovery-marker")); err != nil {
		t.Fatal(err)
	}
	p := testPool()
	now := time.Now().UTC()
	p.Hour = now.Hour()
	p.Minute = now.Minute()
	if err := s.CreateJobPool(ctx, LocalVaultCaller(), p); err != nil {
		t.Fatal(err)
	}
	originalClaim, claimErr := s.ClaimNextObserved(ctx, now, 8, time.Minute, poolSample(now))
	if claimErr != nil {
		t.Fatal(claimErr)
	}
	recoveryKeys := filepath.Join(t.TempDir(), "recovery-key")
	if err := secrets.InitializeIdentity(recoveryKeys); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(t.TempDir(), "export")
	stage := filepath.Join(t.TempDir(), "stage")
	if err := s.ExportVaultRecovery(ctx, LocalVaultCaller(), key, filepath.Join(recoveryKeys, "recipient.txt"), stage, archive); err != nil {
		t.Fatal(err)
	}
	ciphertext, err := privatefs.ReadBoundedBundle(archive, "vault-recovery-v1", []string{"recovery.age"}, secrets.MaxRecoveryCiphertext)
	if err != nil {
		t.Fatal(err)
	}
	for _, marker := range [][]byte{[]byte("synthetic-recovery-marker"), []byte("AGE-SECRET-KEY-")} {
		if bytes.Contains(ciphertext["recovery.age"], marker) {
			t.Fatal("plaintext in export")
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	// Original state and vault key paths no longer exist. Recovery has only the
	// independently encrypted export and its external recovery identity.
	if err := os.Rename(original, original+"-unavailable"); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Dir(key), filepath.Dir(key)+"-unavailable"); err != nil {
		t.Fatal(err)
	}
	restored, newKey := filepath.Join(t.TempDir(), "state"), filepath.Join(t.TempDir(), "key")
	if err := RestoreVaultRecovery(ctx, archive, filepath.Join(recoveryKeys, "identity.txt"), restored, newKey); err != nil {
		t.Fatal(err)
	}
	opened, err := Open(ctx, restored)
	if err != nil {
		t.Fatal(err)
	}
	defer opened.Close()
	pools, poolErr := opened.JobPools(ctx)
	if poolErr != nil || len(pools) != 1 || pools[0].ID != p.ID || len(pools[0].PolicyIDs) != 1 {
		t.Fatal("recovery lost pool", poolErr)
	}
	pending, err := opened.VaultRecoveryPending(ctx)
	if err != nil || !pending {
		t.Fatal("missing recovery fence", err)
	}
	identity, err := secrets.ReadIdentity(filepath.Join(newKey, "identity.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if err := verifyVaultIdentity(ctx, opened.db, identity, true); err != nil {
		t.Fatal("restored key/version integrity", err)
	}
	if _, err := opened.ClaimNext(ctx, time.Now().UTC(), 8, time.Minute); err == nil {
		t.Fatal("restored snapshot granted job claim before external reconciliation")
	}
	inventory, err := opened.Inventory(ctx)
	if err != nil || len(inventory) != 1 || inventory[0].ExecutionID != originalClaim.ExecutionID || !inventory[0].Reconciling {
		t.Fatal("recovery lost protected execution", err)
	}
	claim := originalClaim
	called := false
	if err := opened.UseJobSecret(ctx, claim, VaultReference{ID: "nas-password", Version: 1}, filepath.Join(newKey, "identity.txt"), func(io.Reader) error { called = true; return nil }); err == nil || called {
		t.Fatal("recovery bypassed independent revocation gate")
	}
	if err := RestoreVaultRecovery(ctx, archive, filepath.Join(recoveryKeys, "identity.txt"), restored, filepath.Join(t.TempDir(), "another-key")); err == nil {
		t.Fatal("recovery overwrote existing state")
	}
}

func TestRecoveryRejectsWrongKeyCorruptionAndUnsafeArchive(t *testing.T) {
	s, _, key := vaultFixture(t)
	defer s.Close()
	ctx := context.Background()
	wrong := filepath.Join(t.TempDir(), "wrong")
	if err := secrets.InitializeIdentity(wrong); err != nil {
		t.Fatal(err)
	}
	recovery := filepath.Join(t.TempDir(), "recovery")
	if err := secrets.InitializeIdentity(recovery); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(t.TempDir(), "export")
	if err := s.ExportVaultRecovery(ctx, LocalVaultCaller(), key, filepath.Join(recovery, "recipient.txt"), filepath.Join(t.TempDir(), "stage"), archive); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(t.TempDir(), "out")
	if err := RestoreVaultRecovery(ctx, archive, filepath.Join(wrong, "identity.txt"), output, filepath.Join(t.TempDir(), "key")); err == nil {
		t.Fatal("wrong recovery identity")
	}
	if _, err := os.Lstat(output); !os.IsNotExist(err) {
		t.Fatal("invalid key created restore output")
	}
	files, err := privatefs.ReadBoundedBundle(archive, "vault-recovery-v1", []string{"recovery.age"}, secrets.MaxRecoveryCiphertext)
	if err != nil {
		t.Fatal(err)
	}
	identity, err := secrets.ReadIdentity(filepath.Join(recovery, "identity.txt"))
	if err != nil {
		t.Fatal(err)
	}
	plain, err := secrets.UnsealRecovery(files["recovery.age"], identity)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(plain)
	if _, err := parseVaultArchive(plain); err != nil {
		t.Fatal("valid archive", err)
	}
	contents, err := parseVaultArchive(plain)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(contents["vault-identity.txt"])
	for _, scenario := range []string{"duplicate", "link", "missing", "pax"} {
		var buffer bytes.Buffer
		writer := tar.NewWriter(&buffer)
		names := []string{"manifest.json", "state.db", "vault-identity.txt"}
		if scenario == "duplicate" {
			names = append(names, "manifest.json")
		}
		if scenario == "missing" {
			names = names[:2]
		}
		for _, name := range names {
			data := contents[name]
			header := &tar.Header{Name: name, Size: int64(len(data)), Mode: 0600, Typeflag: tar.TypeReg, Format: tar.FormatUSTAR}
			if name == "state.db" && scenario == "link" {
				header.Typeflag = tar.TypeSymlink
				header.Linkname = "../outside"
				header.Size = 0
				data = nil
			}
			if scenario == "pax" {
				header.Format = tar.FormatPAX
				header.PAXRecords = map[string]string{"comment": "synthetic"}
			}
			if err := writer.WriteHeader(header); err != nil {
				t.Fatal(err)
			}
			if _, err := writer.Write(data); err != nil {
				t.Fatal(err)
			}
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err := parseVaultArchive(buffer.Bytes()); err == nil {
			t.Fatal("unsafe tar accepted", scenario)
		}
	}
	for _, bad := range [][]byte{plain[:len(plain)-512], plain[:len(plain)-1024], append(bytes.Clone(plain), []byte("tail")...)} {
		if _, err := parseVaultArchive(bad); err == nil {
			t.Fatal("incomplete or trailing tar accepted")
		}
	}
	corrupt := bytes.Clone(files["recovery.age"])
	corrupt[len(corrupt)-1] ^= 1
	if err := os.WriteFile(filepath.Join(archive, "recovery.age"), corrupt, 0600); err != nil {
		t.Fatal(err)
	}
	if err := RestoreVaultRecovery(ctx, archive, filepath.Join(recovery, "identity.txt"), output, filepath.Join(t.TempDir(), "key")); err == nil {
		t.Fatal("corrupt export restored")
	}
	for _, name := range []string{"../state.db", "/state.db", "unknown"} {
		if _, err := parseVaultArchive(makeRecoveryTar(t, name)); err == nil {
			t.Fatal("unsafe archive member")
		}
	}
}
