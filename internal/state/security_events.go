package state

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"path/filepath"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/pki"
	"ur-backupos/internal/privatefs"
)

// RecordBrowserEvent receives only a server-verified caller and fixed action.
// Recovery administration remains read-only, including its domain ledger.
func (s *Store) RecordBrowserEvent(ctx context.Context, c VaultCaller, action string) error {
	if c.local || (action != "browser.login" && action != "browser.logout") {
		return errVault
	}
	return s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var pending int
		if tx.QueryRowContext(ctx, "SELECT coalesce(max(recovery_pending),0) FROM vault_config").Scan(&pending) != nil || pending != 0 {
			return errVault
		}
		p, err := vaultActor(ctx, tx, c, time.Now())
		if err != nil || (p.Role != access.Administrator && p.Role != access.BackupOperator && p.Role != access.Auditor) {
			return errVault
		}
		return vaultEvent(ctx, tx, p.ID, p.ID, "", action, true, time.Now().UTC())
	})
}

// AuditedPKI is a LOCAL owner operation while holding this store's exclusive
// process lock. A committed preparation precedes key access/signing. A missing
// completion after process loss is deliberately never inferred as success.
func (s *Store) AuditedPKI(ctx context.Context, kind, authority, identity, request, destination, recipient string) error {
	// root and intermediate (#105, stage 3) reuse the audited event kinds of
	// creating a CA and issuing a certificate; the subject is the new
	// certificate's digest either way.
	audit, name := kind, "certificate.pem"
	switch kind {
	case "ca":
		name = "ca.pem"
	case "issue":
	case "root":
		audit, name = "ca", "ca.pem"
	case "intermediate":
		audit, name = "issue", "intermediate.pem"
	default:
		return errVault
	}
	return s.auditedPKI(ctx, audit, func() (string, error) {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		var err error
		switch kind {
		case "ca":
			err = pki.InitializeAuthority(destination, recipient)
		case "issue":
			err = pki.Issue(authority, identity, request, destination)
		case "root":
			err = pki.InitializeRoot(destination, recipient)
		case "intermediate":
			err = pki.IssueIntermediate(authority, identity, request, destination)
		}
		if err != nil {
			return "", err
		}
		raw, err := privatefs.ReadPrivate(filepath.Join(destination, name), 64<<10)
		block, rest := pem.Decode(raw)
		if err != nil || block == nil || block.Type != "CERTIFICATE" || len(rest) != 0 {
			return "", errVault
		}
		sum := sha256.Sum256(block.Bytes)
		return hex.EncodeToString(sum[:]), nil
	})
}

// The callback is package-private and owned by the offline issuer, never wire
// input. The CLI holds the exclusive process lock across both audit commits.
func (s *Store) auditedPKI(ctx context.Context, kind string, issue func() (string, error)) error {
	if kind != "ca" && kind != "issue" {
		return errVault
	}

	operation := randomID()
	err := s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var pending, count int
		if tx.QueryRowContext(ctx, "SELECT coalesce(max(recovery_pending),0) FROM vault_config").Scan(&pending) != nil || pending != 0 {
			return errVault
		}
		if tx.QueryRowContext(ctx, "SELECT count(*) FROM vault_events").Scan(&count) != nil || count > maxVaultEvents-2 {
			return errVault
		}
		return vaultEvent(ctx, tx, "local-admin", operation, "", "pki."+kind+"-prepared", true, time.Now().UTC())
	})
	if err != nil {
		return errors.New("issuer audit preparation unavailable")
	}
	subject, operationErr := issue()
	if operationErr != nil || !validFingerprint(subject) {
		subject = operation
		if operationErr == nil {
			operationErr = errVault
		}
	}

	// Even cancellation records the bounded outcome, without copying raw errors.
	finish, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err = s.transaction(finish, func(ctx context.Context, tx *sql.Tx) error {
		return vaultEvent(ctx, tx, "local-admin", subject, operation, "pki."+kind+"-completed", operationErr == nil, time.Now().UTC())
	})
	if err != nil {
		return errors.New("issuer completion audit not confirmed; inspect prepared operation and bundle before retry")
	}
	if operationErr != nil {
		return errors.New("offline issuer operation rejected; inspect protected local state")
	}
	return nil
}

type IdentityMetadata struct {
	ID                       string
	Role                     access.Role
	State                    string
	SourceIDs, RepositoryIDs []string
}

// ListIdentities exposes no grants, credential hashes or tokens. Inventory is
// an administrator operation, rechecked in the same transaction as the read.
func (s *Store) ListIdentities(ctx context.Context, c VaultCaller) ([]IdentityMetadata, error) {
	var out []IdentityMetadata
	err := s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		p, err := vaultActor(ctx, tx, c, time.Now())
		if err != nil || !p.Allows(access.ManageIdentities, access.Scope{}) {
			return errIdentity
		}
		rows, err := tx.QueryContext(ctx, "SELECT id FROM identities ORDER BY id LIMIT 257")
		if err != nil {
			return err
		}
		var ids []string
		for rows.Next() {
			var id string
			if err = rows.Scan(&id); err != nil {
				break
			}
			ids = append(ids, id)
		}
		rowErr := rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		if rowErr != nil || len(ids) > maxIdentities {
			return errIdentity
		}
		for _, id := range ids {
			p, status, err := identityPrincipal(ctx, tx, id)
			if err != nil {
				return err
			}
			out = append(out, IdentityMetadata{p.ID, p.Role, status, p.SourceIDs, p.RepositoryIDs})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
