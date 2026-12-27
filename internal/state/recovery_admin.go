package state

import (
	"context"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"encoding/pem"
	"path/filepath"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/auditnet"
	"ur-backupos/internal/auditwire"
	"ur-backupos/internal/pki"
	"ur-backupos/internal/privatefs"
)

func (s *Store) PrepareRecoveryAdministrator(ctx context.Context, recipientFile, destination string) error {
	a, err := s.AuditStatus(ctx)
	if err != nil || a.RestoreID == "" || a.AdminKey != "" || a.Grant != nil {
		return errAudit
	}
	pending, err := s.VaultRecoveryPending(ctx)
	if err != nil || !pending {
		return errAudit
	}
	if err = pki.CreateRequest(destination, recipientFile); err != nil {
		return err
	}
	data, err := privatefs.ReadPrivate(filepath.Join(destination, "request.pem"), 16<<10)
	if err != nil {
		return errAudit
	}
	block, _ := pem.Decode(data)
	if block == nil {
		return errAudit
	}
	csr, err := x509.ParseCertificateRequest(block.Bytes)
	if err != nil || csr.CheckSignature() != nil {
		return errAudit
	}
	hash := snapshotHash(csr.RawSubjectPublicKeyInfo)
	return s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		current, e := auditInfo(ctx, tx)
		if e != nil || current.RestoreID != a.RestoreID || current.Snapshot != a.Snapshot || current.AdminKey != "" || current.Grant != nil {
			return errAudit
		}
		_, e = tx.ExecContext(ctx, "UPDATE audit_control SET admin_key=? WHERE id=1", hash)
		return e
	})
}

func (s *Store) EnableRecoveryAdministration(ctx context.Context, authority, writer *auditnet.Client, adminCertificateFile, clientCAFile string) error {
	if !authority.SameEndpoint(writer) || authority.Fingerprint() == writer.Fingerprint() {
		return errAudit
	}
	data, err := privatefs.ReadPrivate(adminCertificateFile, 16<<10)
	if err != nil {
		return errAudit
	}
	ca, err := privatefs.ReadPrivate(clientCAFile, 64<<10)
	roots := x509.NewCertPool()
	if err != nil || !roots.AppendCertsFromPEM(ca) {
		return errAudit
	}
	credential, err := access.VerifyClientPEM(data, roots, time.Now())
	if err != nil {
		return errAudit
	}
	block, _ := pem.Decode(data)
	if block == nil {
		return errAudit
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return errAudit
	}
	a, err := s.AuditStatus(ctx)
	if err != nil || a.RestoreID == "" || a.AdminKey == "" || snapshotHash(cert.RawSubjectPublicKeyInfo) != a.AdminKey {
		return errAudit
	}
	if a.Grant != nil {
		if a.Grant.Admin != credential.Fingerprint() || a.Grant.Writer != writer.Fingerprint() {
			return errAudit
		}
		return s.CheckRecoveryAdministration(ctx, writer)
	}
	request := auditwire.RecoveryRequest{Instance: a.Instance, SourceEpoch: a.Epoch, RestoreID: a.RestoreID, Snapshot: a.Snapshot, Admin: credential.Fingerprint(), Writer: writer.Fingerprint(), BaseVault: a.VaultArchived, BaseIdentity: a.IdentityArchived}
	grant, err := authority.Recover(ctx, request)
	if err != nil || grant.RecoveryRequest != request || grant.Authority != authority.Fingerprint() || grant.Epoch <= a.Epoch || !auditwire.Hex(grant.ID, 16) {
		return errAudit
	}
	head, err := writer.Head(ctx)
	if err != nil || !head.Valid() || head.Grant == nil || *head.Grant != grant || head.Writer != writer.Fingerprint() {
		return errAudit
	}
	return s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		current, e := auditInfo(ctx, tx)
		if e != nil || current.Instance != a.Instance || current.Epoch != a.Epoch || current.RestoreID != a.RestoreID || current.Snapshot != a.Snapshot || current.AdminKey != a.AdminKey || current.Grant != nil {
			return errAudit
		}
		var pending int
		if tx.QueryRowContext(ctx, "SELECT recovery_pending FROM vault_config WHERE id=1").Scan(&pending) != nil || pending != 1 {
			return errAudit
		}
		var collisions int
		if tx.QueryRowContext(ctx, "SELECT (SELECT count(*) FROM identity_credentials WHERE fingerprint=?)+(SELECT count(*) FROM identity_invitations WHERE fingerprint=?)", grant.Admin, grant.Admin).Scan(&collisions) != nil || collisions != 0 {
			return errAudit
		}
		rows, e := tx.QueryContext(ctx, "SELECT id FROM identities WHERE state!='revoked' ORDER BY id LIMIT 257")
		if e != nil {
			return e
		}
		var ids []string
		for rows.Next() {
			var id string
			if e = rows.Scan(&id); e != nil {
				break
			}
			ids = append(ids, id)
		}
		readErr := rows.Err()
		rows.Close()
		if e != nil || readErr != nil || len(ids) > maxIdentities {
			return errAudit
		}
		now := time.Now().UTC()
		for _, id := range ids {
			if e = s.revokeIdentityTx(ctx, tx, id, "local-admin", now); e != nil {
				return e
			}
		}
		var count int
		if tx.QueryRowContext(ctx, "SELECT count(*) FROM audit_receipts").Scan(&count) != nil || count >= 65536 {
			return errAudit
		}
		digest, _, e := auditwire.Digest(grant)
		if e != nil {
			return e
		}
		raw, e := json.Marshal(grant)
		if e != nil {
			return e
		}
		if _, e = tx.ExecContext(ctx, "INSERT INTO audit_receipts VALUES(?,'recovery',?,?,?,?)", grant.ID, grant.Epoch, digest, a.VaultArchived, a.IdentityArchived); e != nil {
			return e
		}
		if _, e = tx.ExecContext(ctx, "DELETE FROM audit_pending WHERE id=1"); e != nil {
			return e
		}
		_, e = tx.ExecContext(ctx, "UPDATE audit_control SET epoch=?,grant=?,required=1 WHERE id=1", grant.Epoch, raw)
		return e
	})
}

// This authorizes only fresh read-only administration, never backend work.
func (s *Store) CheckRecoveryAdministration(ctx context.Context, client *auditnet.Client) error {
	a, err := s.AuditStatus(ctx)
	if err != nil || a.Grant == nil || a.Grant.Writer != client.Fingerprint() {
		return errAudit
	}
	h, err := client.Head(ctx)
	if err != nil || !h.Valid() || h.Instance != a.Instance || h.Epoch != a.Epoch || h.Writer != client.Fingerprint() || h.Grant == nil || *h.Grant != *a.Grant {
		return errAudit
	}
	return nil
}
