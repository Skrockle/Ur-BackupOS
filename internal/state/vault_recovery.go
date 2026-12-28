package state

import (
	"archive/tar"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"filippo.io/age"

	"ur-backupos/internal/access"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/secrets"
	"ur-backupos/internal/strictjson"
)

var errVaultRecovery = errors.New("vault recovery not confirmed")

type vaultManifest struct {
	Format   int    `json:"format"`
	Schema   int    `json:"schema"`
	ExportID string `json:"export_id"`
}

func verifyVaultIdentity(ctx context.Context, db schemaReader, identity string, allowPending bool) error {
	key, err := age.ParseX25519Identity(identity)
	if err != nil {
		return errVault
	}
	var recipient string
	var pending int
	if err = db.QueryRowContext(ctx, "SELECT recipient,recovery_pending FROM vault_config WHERE id=1").Scan(&recipient, &pending); err != nil || key.Recipient().String() != recipient || (!allowPending && pending != 0) {
		return errVault
	}
	versions, err := allVaultVersions(ctx, db)
	if err != nil {
		return err
	}
	for _, m := range versions {
		value, err := decryptVaultVersion(ctx, db, m, identity)
		clear(value)
		if err != nil {
			return err
		}
	}
	return nil
}

func allVaultVersions(ctx context.Context, db schemaReader) ([]VaultSecret, error) {
	rows, err := db.QueryContext(ctx, "SELECT s.id,s.source_id,s.repository_id,s.purpose,v.version FROM vault_secrets s JOIN vault_versions v ON v.secret_id=s.id ORDER BY s.id,v.version LIMIT 1025")
	if err != nil {
		return nil, err
	}
	var versions []VaultSecret
	for rows.Next() {
		var m VaultSecret
		if err = rows.Scan(&m.ID, &m.SourceID, &m.RepositoryID, &m.Purpose, &m.Version); err != nil {
			break
		}
		versions = append(versions, m)
	}
	readErr := rows.Err()
	closeErr := rows.Close()
	if err != nil || readErr != nil || closeErr != nil || len(versions) > maxVaultVersions {
		return nil, errVault
	}
	return versions, nil
}

func (s *Store) ExportVaultRecovery(ctx context.Context, c VaultCaller, identityFile, recipientFile, stage, destination string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	exportID := randomID()
	var identity, recipient string
	if err := s.vaultOperation(ctx, c, "recovery.prepared", exportID, func(ctx context.Context, tx *sql.Tx, p access.Principal) error {
		if p.Role != access.Administrator {
			return errVault
		}
		var err error
		identity, err = secrets.ReadIdentity(identityFile)
		if err != nil {
			return err
		}
		recipient, err = secrets.ReadRecipient(recipientFile)
		if err != nil {
			return err
		}
		return verifyVaultIdentity(ctx, tx, identity, false)
	}); err != nil {
		return err
	}
	if err := s.Backup(ctx, stage); err != nil {
		return err
	}
	dbBytes, err := privatefs.ReadPrivate(filepath.Join(stage, "state.db"), maxDatabaseBytes)
	if err != nil {
		return errVaultRecovery
	}
	manifest, err := json.Marshal(vaultManifest{Format: 1, Schema: schemaVersion, ExportID: exportID})
	if err != nil {
		return errVaultRecovery
	}
	var payload bytes.Buffer
	defer func() { clear(payload.Bytes()) }()
	writer := tar.NewWriter(&payload)
	for _, member := range []struct {
		name string
		data []byte
	}{{"manifest.json", manifest}, {"state.db", dbBytes}, {"vault-identity.txt", []byte(identity + "\n")}} {
		header := &tar.Header{Name: member.name, Mode: 0600, Size: int64(len(member.data)), Typeflag: tar.TypeReg, Format: tar.FormatUSTAR}
		if err = writer.WriteHeader(header); err != nil {
			return errVaultRecovery
		}
		if _, err = writer.Write(member.data); err != nil {
			return errVaultRecovery
		}
	}
	if err = writer.Close(); err != nil || ctx.Err() != nil {
		return errVaultRecovery
	}
	encrypted, err := secrets.SealRecovery(payload.Bytes(), recipient)
	if err != nil {
		return errVaultRecovery
	}
	if err = ctx.Err(); err != nil {
		return errVaultRecovery
	}
	if err = privatefs.CreateBoundedBundle(destination, "vault-recovery-v1", map[string][]byte{"recovery.age": encrypted}, secrets.MaxRecoveryCiphertext); err != nil {
		return errVaultRecovery
	}
	return s.vaultOperation(ctx, c, "recovery.completed", exportID, func(ctx context.Context, tx *sql.Tx, p access.Principal) error {
		if p.Role != access.Administrator {
			return errVault
		}
		_, err := vaultConfig(ctx, tx)
		return err
	})
}

func parseVaultArchive(plain []byte) (map[string][]byte, error) {
	if len(plain) == 0 || len(plain) > secrets.MaxRecoveryPlaintext {
		return nil, errVaultRecovery
	}
	source := bytes.NewReader(plain)
	reader := tar.NewReader(source)
	files := map[string][]byte{}
	for {
		before := source.Len()
		header, err := reader.Next()
		if err == io.EOF {
			// tar.Reader accepts bare EOF as well as a proper trailer. Our export
			// contract requires the complete pair of standard zero end blocks.
			if before-source.Len() < 1024 {
				return nil, errVaultRecovery
			}
			break
		}
		if err != nil {
			return nil, errVaultRecovery
		}
		limit := 0
		switch header.Name {
		case "manifest.json":
			limit = 1024
		case "state.db":
			limit = maxDatabaseBytes
		case "vault-identity.txt":
			limit = 128
		default:
			return nil, errVaultRecovery
		}
		if header.Typeflag != tar.TypeReg || header.Format != tar.FormatUSTAR || header.Linkname != "" || len(header.PAXRecords) != 0 || len(header.Xattrs) != 0 || header.Size < 1 || header.Size > int64(limit) || files[header.Name] != nil {
			return nil, errVaultRecovery
		}
		data, err := io.ReadAll(io.LimitReader(reader, int64(limit)+1))
		if err != nil || int64(len(data)) != header.Size {
			return nil, errVaultRecovery
		}
		files[header.Name] = data
	}
	if len(files) != 3 || source.Len() != 0 {
		return nil, errVaultRecovery
	}
	var manifest vaultManifest
	if strictjson.Decode(files["manifest.json"], &manifest) != nil || manifest.Format != 1 || manifest.Schema < 4 || manifest.Schema > schemaVersion || !validRandomID(manifest.ExportID) || !bytes.HasPrefix(files["state.db"], []byte("SQLite format 3\x00")) {
		return nil, errVaultRecovery
	}
	if _, err := age.ParseX25519Identity(strings.TrimSpace(string(files["vault-identity.txt"]))); err != nil {
		return nil, errVaultRecovery
	}
	return files, nil
}

// RestoreVaultRecovery deliberately cannot activate a server. It validates all
// versions on new paths and commits recovery_pending BEFORE state.db is named.
// No command clears that gate without the later external revocation workflow.
func RestoreVaultRecovery(ctx context.Context, bundle, identityFile, stateOut, keyOut string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	if ctx.Err() != nil {
		return errVaultRecovery
	}
	stateOut, err := canonicalDestination(stateOut)
	if err != nil {
		return err
	}
	keyOut, err = canonicalDestination(keyOut)
	if err != nil {
		return err
	}
	if stateOut == keyOut || strings.HasPrefix(keyOut, stateOut+string(filepath.Separator)) || strings.HasPrefix(stateOut, keyOut+string(filepath.Separator)) {
		return errVaultRecovery
	}
	files, err := privatefs.ReadBoundedBundle(bundle, "vault-recovery-v1", []string{"recovery.age"}, secrets.MaxRecoveryCiphertext)
	if err != nil {
		return errVaultRecovery
	}
	recoveryIdentity, err := secrets.ReadIdentity(identityFile)
	if err != nil {
		return errVaultRecovery
	}
	plain, err := secrets.UnsealRecovery(files["recovery.age"], recoveryIdentity)
	if err != nil {
		return errVaultRecovery
	}
	defer clear(plain)
	contents, err := parseVaultArchive(plain)
	if err != nil {
		return errVaultRecovery
	}
	defer clear(contents["vault-identity.txt"])
	identity := strings.TrimSpace(string(contents["vault-identity.txt"]))
	key, err := age.ParseX25519Identity(identity)
	if err != nil {
		return errVaultRecovery
	}
	if ctx.Err() != nil {
		return errVaultRecovery
	}
	if err = privatefs.CreateBoundedBundle(stateOut, "vault-restore-stage-v1", map[string][]byte{"state.db.partial": contents["state.db"]}, maxDatabaseBytes); err != nil {
		return errVaultRecovery
	}
	stage := filepath.Join(stateOut, "state.db.partial")
	var manifest vaultManifest
	if strictjson.Decode(contents["manifest.json"], &manifest) != nil {
		return errVaultRecovery
	}
	check, err := connect(stage, true)
	if err != nil {
		return errVaultRecovery
	}
	err = validateVersion(ctx, check, manifest.Schema)
	if err == nil {
		err = verifyVaultIdentity(ctx, check, identity, true)
	}
	closeErr := check.Close()
	if err != nil || closeErr != nil {
		return errVaultRecovery
	}
	db, err := connect(stage, false)
	if err != nil {
		return errVaultRecovery
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return errVaultRecovery
	}
	defer tx.Rollback()
	if manifest.Schema == 4 {
		if err = migrateAuditTx(ctx, tx, snapshotHash(contents["state.db"])); err != nil {
			return errVaultRecovery
		}
	}
	if manifest.Schema <= 5 {
		if err = migrateSecurityTx(ctx, tx); err != nil {
			return errVaultRecovery
		}
	}
	if manifest.Schema <= 6 {
		if err = migrateConfigurationTx(ctx, tx); err != nil {
			return errVaultRecovery
		}
	}
	if manifest.Schema <= 7 {
		if err = migratePoolsTx(ctx, tx); err != nil {
			return errVaultRecovery
		}
	}
	if manifest.Schema <= 8 {
		if err = migrateDispatchTx(ctx, tx); err != nil {
			return errVaultRecovery
		}
	}
	if manifest.Schema <= 9 {
		if err = migrateAdmissionTx(ctx, tx); err != nil {
			return errVaultRecovery
		}
	}
	if manifest.Schema <= 10 {
		if err = migrateRestoreRequestsTx(ctx, tx); err != nil {
			return errVaultRecovery
		}
	}
	if manifest.Schema <= 11 {
		if err = migrateRestoreRejectionsTx(ctx, tx); err != nil {
			return errVaultRecovery
		}
	}
	if manifest.Schema <= 12 {
		if err = migrateCatalogRequestsTx(ctx, tx); err != nil {
			return errVaultRecovery
		}
	}
	if manifest.Schema <= 13 {
		if err = migrateDenialEventsTx(ctx, tx); err != nil {
			return errVaultRecovery
		}
	}
	if manifest.Schema <= 14 {
		if err = migrateRetentionPinsTx(ctx, tx); err != nil {
			return errVaultRecovery
		}
	}
	if manifest.Schema <= 15 {
		if err = migratePruneRequestsTx(ctx, tx); err != nil {
			return errVaultRecovery
		}
	}
	if manifest.Schema <= 16 {
		if err = migrateDbBackupsTx(ctx, tx); err != nil {
			return errVaultRecovery
		}
	}
	if manifest.Schema <= 17 {
		if err = migrateSourceSelectionTx(ctx, tx); err != nil {
			return errVaultRecovery
		}
	}
	if manifest.Schema <= 18 {
		if err = migrateJobTimesTx(ctx, tx); err != nil {
			return errVaultRecovery
		}
	}
	if manifest.Schema <= 19 {
		if err = migrateJobFailuresTx(ctx, tx); err != nil {
			return errVaultRecovery
		}
	}
	if manifest.Schema <= 20 {
		if err = migrateConsoleAccountsTx(ctx, tx); err != nil {
			return errVaultRecovery
		}
	}
	if manifest.Schema <= 21 {
		if err = migrateSystemEventsTx(ctx, tx); err != nil {
			return errVaultRecovery
		}
	}
	if manifest.Schema <= 22 {
		if err = migrateBackupStatsTx(ctx, tx); err != nil {
			return errVaultRecovery
		}
	}
	if manifest.Schema <= 23 {
		if err = migrateQuotaCauseTx(ctx, tx); err != nil {
			return errVaultRecovery
		}
	}
	if manifest.Schema <= 24 {
		if err = migrateLedgersTx(ctx, tx); err != nil {
			return errVaultRecovery
		}
	}
	if manifest.Schema <= 25 {
		if err = migrateFirstRunTx(ctx, tx); err != nil {
			return errVaultRecovery
		}
	}
	if manifest.Schema <= 26 {
		if err = migrateRecoveryMailTx(ctx, tx); err != nil {
			return errVaultRecovery
		}
	}
	// A recovered state had its administrators; it never offers the setup.
	if _, err = tx.ExecContext(ctx, "DELETE FROM appliance_setup"); err != nil {
		return errVaultRecovery
	}
	result, err := tx.ExecContext(ctx, "UPDATE vault_config SET recovery_pending=1 WHERE id=1")
	if err != nil {
		return errVaultRecovery
	}
	count, err := result.RowsAffected()
	if err != nil || count != 1 {
		return errVaultRecovery
	}
	if _, err = tx.ExecContext(ctx, "UPDATE audit_control SET restore_id=?,snapshot=?,admin_key='',grant=X'' WHERE id=1", randomID(), snapshotHash(contents["state.db"])); err != nil {
		return errVaultRecovery
	}
	if strictjson.Decode(contents["manifest.json"], &manifest) != nil {
		return errVaultRecovery
	}
	if room := vaultRoom(ctx, tx, "recovery.staged", 1); room != nil && room != ErrLedgerFull {
		return errVaultRecovery
	} else if room == nil {
		if err = vaultEvent(ctx, tx, "local-admin", manifest.ExportID, "", "recovery.staged", true, time.Now().UTC()); err != nil {
			return errVaultRecovery
		}
	}
	if err = validateVersion(ctx, tx, schemaVersion); err != nil {
		return errVaultRecovery
	}
	if err = tx.Commit(); err != nil {
		return errVaultRecovery
	}
	var busy, log, done int
	if err = db.QueryRowContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &log, &done); err != nil || busy != 0 {
		return errVaultRecovery
	}
	if err = db.Close(); err != nil {
		return errVaultRecovery
	}
	f, err := os.OpenFile(stage, os.O_RDWR, 0)
	if err != nil {
		return errVaultRecovery
	}
	syncErr := f.Sync()
	closeErr = f.Close()
	if syncErr != nil || closeErr != nil || ctx.Err() != nil {
		return errVaultRecovery
	}
	if err = os.Rename(stage, filepath.Join(stateOut, "state.db")); err != nil {
		return errVaultRecovery
	}
	if err = privatefs.SyncDirectory(stateOut); err != nil {
		return errVaultRecovery
	}
	if err = privatefs.CreateBundle(keyOut, "age-identity-v1", map[string][]byte{"identity.txt": []byte(identity + "\n"), "recipient.txt": []byte(key.Recipient().String() + "\n")}); err != nil {
		return errVaultRecovery
	}
	restored, err := Open(ctx, stateOut)
	if err != nil {
		return errVaultRecovery
	}
	pending, checkErr := restored.VaultRecoveryPending(ctx)
	closeErr = restored.Close()
	if checkErr != nil || closeErr != nil || !pending {
		return errVaultRecovery
	}
	return nil
}
