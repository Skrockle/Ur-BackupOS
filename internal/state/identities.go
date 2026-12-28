package state

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"slices"
	"sort"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/auditwire"
)

const maxIdentities = 256

var errIdentity = errors.New("identity operation rejected")

func validFingerprint(v string) bool {
	if len(v) != 64 {
		return false
	}
	b, e := hex.DecodeString(v)
	return e == nil && hex.EncodeToString(b) == v
}
func invitationHash(raw string) (string, bool) {
	if len(raw) != 43 {
		return "", false
	}
	b, e := base64.RawURLEncoding.DecodeString(raw)
	if e != nil || len(b) != 32 || base64.RawURLEncoding.EncodeToString(b) != raw {
		return "", false
	}
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:]), true
}
func newInvitationToken() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func identityPrincipal(ctx context.Context, db schemaReader, id string) (access.Principal, string, error) {
	p := access.Principal{ID: id}
	var state string
	if err := db.QueryRowContext(ctx, "SELECT role,state FROM identities WHERE id=?", id).Scan(&p.Role, &state); err != nil {
		return p, "", errIdentity
	}
	read := func(query string) ([]string, error) {
		rows, err := db.QueryContext(ctx, query, id)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var ids []string
		for rows.Next() {
			var value string
			if err = rows.Scan(&value); err != nil {
				return nil, err
			}
			ids = append(ids, value)
			if len(ids) > 64 {
				return nil, errIdentity
			}
		}
		return ids, rows.Err()
	}
	var err error
	p.SourceIDs, err = read("SELECT source_id FROM identity_sources WHERE identity_id=? ORDER BY source_id LIMIT 65")
	if err != nil {
		return p, "", errIdentity
	}
	p.RepositoryIDs, err = read("SELECT repository_id FROM identity_repositories WHERE identity_id=? ORDER BY repository_id LIMIT 65")
	if err != nil || p.Validate() != nil {
		return p, "", errIdentity
	}
	return p, state, nil
}

func samePrincipal(a, b access.Principal) bool {
	sources := slices.Clone(b.SourceIDs)
	repos := slices.Clone(b.RepositoryIDs)
	sort.Strings(sources)
	sort.Strings(repos)
	return a.ID == b.ID && a.Role == b.Role && slices.Equal(a.SourceIDs, sources) && slices.Equal(a.RepositoryIDs, repos)
}

func addIdentityEvent(ctx context.Context, tx *sql.Tx, actor, subject, action string, now time.Time, revoking bool) error {
	used, err := ledgerUsed(ctx, tx, "identity_events")
	if err != nil {
		return errIdentity
	}
	if used >= maxIdentityEvents {
		if revoking {
			return nil
		}
		return errors.New("identity audit capacity reached")
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO identity_events(occurred,actor,subject,action) VALUES(?,?,?,?)", now.Unix(), actor, subject, action)
	return err
}

func identityCapacity(ctx context.Context, tx *sql.Tx, table string, maximum int) error {
	var count int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&count); err != nil || count >= maximum {
		return errors.New("identity capacity reached")
	}
	return nil
}

func insertInvitation(ctx context.Context, tx *sql.Tx, id string, cert access.Certificate, old any, now time.Time, ttl time.Duration) (string, error) {
	if err := identityCapacity(ctx, tx, "identity_invitations", maxIdentityInvitations); err != nil {
		return "", err
	}
	// Only computers may hold a certificate for longer than a day.
	var role access.Role
	if err := tx.QueryRowContext(ctx, "SELECT role FROM identities WHERE id=?", id).Scan(&role); err != nil || !cert.Fits(role) {
		return "", errIdentity
	}
	var pending, known int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM identity_invitations WHERE consumed=0 AND expires>? AND (identity_id=? OR fingerprint=?)", now.Unix(), id, cert.Fingerprint()).Scan(&pending); err != nil || pending != 0 {
		return "", errIdentity
	}
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM identity_credentials WHERE fingerprint=?", cert.Fingerprint()).Scan(&known); err != nil || known != 0 {
		return "", errIdentity
	}
	token := newInvitationToken()
	hash, _ := invitationHash(token)
	expires := now.Add(ttl)
	if cert.NotAfter().Before(expires) {
		expires = cert.NotAfter()
	}
	if previous, ok := old.(string); ok {
		var end int64
		if err := tx.QueryRowContext(ctx, "SELECT not_after FROM identity_credentials WHERE fingerprint=?", previous).Scan(&end); err != nil {
			return "", errIdentity
		}
		if time.Unix(end, 0).Before(expires) {
			expires = time.Unix(end, 0)
		}
	}
	_, err := tx.ExecContext(ctx, "INSERT INTO identity_invitations(token_hash,identity_id,fingerprint,not_before,not_after,issued,expires,old_fingerprint) VALUES(?,?,?,?,?,?,?,?)", hash, id, cert.Fingerprint(), cert.NotBefore().Unix(), cert.NotAfter().Unix(), now.Unix(), expires.Unix(), old)
	return token, err
}

// InviteIdentity is a trusted LOCAL controller-owner operation. Network clients
// never supply their own principal or scope. Only validated public cert metadata
// enters the store; private keys are not part of this API.
func (s *Store) InviteIdentity(ctx context.Context, p access.Principal, cert access.Certificate, now time.Time) (string, error) {
	if !validTime(now) || p.Validate() != nil || p.ID == "local-admin" || !cert.Valid(now) || p.Role == access.DevelopmentStatus || p.Role == access.Scraper {
		return "", errIdentity
	}
	var token string
	err := s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var exists int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM identities WHERE id=?", p.ID).Scan(&exists); err != nil {
			return errIdentity
		}
		if exists != 0 {
			old, status, err := identityPrincipal(ctx, tx, p.ID)
			if err != nil || status != "pending" || !samePrincipal(old, p) {
				return errIdentity
			}
		} else {
			if err := identityCapacity(ctx, tx, "identities", maxIdentities); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO identities(id,role,state) VALUES(?,?,'pending')", p.ID, string(p.Role)); err != nil {
				return errIdentity
			}
			for _, id := range p.SourceIDs {
				if _, err := tx.ExecContext(ctx, "INSERT INTO identity_sources VALUES(?,?)", p.ID, id); err != nil {
					return errIdentity
				}
			}
			for _, id := range p.RepositoryIDs {
				if _, err := tx.ExecContext(ctx, "INSERT INTO identity_repositories VALUES(?,?)", p.ID, id); err != nil {
					return errIdentity
				}
			}
		}
		if p.Role == access.Agent {
			var overlaps int
			if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM identities i WHERE i.role='agent' AND i.state!='revoked' AND i.id!=? AND (EXISTS(SELECT 1 FROM identity_sources s WHERE s.identity_id=i.id AND s.source_id=?) OR EXISTS(SELECT 1 FROM identity_repositories r WHERE r.identity_id=i.id AND r.repository_id=?))`, p.ID, p.SourceIDs[0], p.RepositoryIDs[0]).Scan(&overlaps); err != nil || overlaps != 0 {
				return errIdentity
			}
		}
		var err error
		token, err = insertInvitation(ctx, tx, p.ID, cert, nil, now, 10*time.Minute)
		if err != nil {
			return err
		}
		return addIdentityEvent(ctx, tx, "local-admin", p.ID, "identity.invited", now, false)
	})
	if err != nil {
		return "", err
	}
	return token, nil
}

func identityDenial(ctx context.Context, tx *sql.Tx, now time.Time) error {
	_, err := tx.ExecContext(ctx, "UPDATE identity_denials SET count=min(count+1,9223372036854775806),last_at=max(last_at,?) WHERE id=1", now.Unix())
	return err
}

// NoteIdentityDenial counts a refused request and records it, see Denied.
func (s *Store) NoteIdentityDenial(ctx context.Context, by Denied, now time.Time) error {
	if !validTime(now) {
		return errIdentity
	}
	return s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := identityDenial(ctx, tx, now); err != nil {
			return err
		}
		var pending int
		if tx.QueryRowContext(ctx, "SELECT coalesce(max(recovery_pending),0) FROM vault_config").Scan(&pending) != nil || pending != 0 {
			return nil
		}
		// The denial fact itself leaves the local counter as a bounded,
		// sanitized change-ledger event that the independent witness
		// acknowledges. No attempted input values are preserved.
		return noteDenialTx(ctx, tx, by, now)
	})
}

func authenticateIdentity(ctx context.Context, db schemaReader, fp string, now time.Time) (access.Principal, error) {
	var id string
	if err := db.QueryRowContext(ctx, "SELECT identity_id FROM identity_credentials WHERE fingerprint=? AND revoked_at=0 AND not_before<=? AND not_after>?", fp, now.Unix(), now.Unix()).Scan(&id); err != nil {
		return access.Principal{}, errIdentity
	}
	p, status, err := identityPrincipal(ctx, db, id)
	if err != nil || status != "active" {
		return access.Principal{}, errIdentity
	}
	return p, nil
}
func (s *Store) AuthenticateIdentity(ctx context.Context, fp string, now time.Time) (access.Principal, error) {
	if !validFingerprint(fp) || !validTime(now) {
		return access.Principal{}, errIdentity
	}
	var p access.Principal
	err := s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var err error
		p, err = authenticateIdentity(ctx, tx, fp, now)
		return err
	})
	if err != nil {
		return access.Principal{}, err
	}
	return p, nil
}

func (s *Store) BeginRotation(ctx context.Context, oldFP string, cert access.Certificate, now time.Time) (string, error) {
	if !validFingerprint(oldFP) || !validTime(now) || !cert.Valid(now) || oldFP == cert.Fingerprint() {
		return "", errIdentity
	}
	var token string
	err := s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		p, err := authenticateIdentity(ctx, tx, oldFP, now)
		if err != nil {
			return err
		}
		token, err = insertInvitation(ctx, tx, p.ID, cert, oldFP, now, 5*time.Minute)
		if err != nil {
			return err
		}
		return addIdentityEvent(ctx, tx, p.ID, p.ID, "credential.rotation-prepared", now, false)
	})
	if err != nil {
		return "", err
	}
	return token, nil
}

// EnrollIdentity must receive a CA-verified certificate from the live TLS peer.
// Denial accounting commits independently of the rejected mutation; no raw
// token, peer-provided name, address or arbitrary error text is retained.
func (s *Store) EnrollIdentity(ctx context.Context, token string, cert access.Certificate, now time.Time) (access.Principal, error) {
	if !validTime(now) {
		return access.Principal{}, errIdentity
	}
	hash, valid := invitationHash(token)
	var p access.Principal
	denied := false
	err := s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		reject := func() error {
			denied = true
			return identityDenial(ctx, tx, now)
		}
		if !valid || !cert.Valid(now) {
			return reject()
		}
		var id, fp string
		var before, after, issued, expires int64
		var consumed int
		var old sql.NullString
		if err := tx.QueryRowContext(ctx, "SELECT identity_id,fingerprint,not_before,not_after,issued,expires,consumed,old_fingerprint FROM identity_invitations WHERE token_hash=?", hash).Scan(&id, &fp, &before, &after, &issued, &expires, &consumed, &old); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return reject()
			}
			return errIdentity
		}
		if consumed != 0 || fp != cert.Fingerprint() || before != cert.NotBefore().Unix() || after != cert.NotAfter().Unix() || now.Unix() < issued || now.Unix() >= expires {
			return reject()
		}
		var status string
		var err error
		p, status, err = identityPrincipal(ctx, tx, id)
		if err != nil {
			return err
		}
		if (old.Valid && status != "active") || (!old.Valid && status != "pending") {
			return reject()
		}
		if old.Valid {
			previous, err := authenticateIdentity(ctx, tx, old.String, now)
			if err != nil || previous.ID != id {
				return reject()
			}
		}
		if err = identityCapacity(ctx, tx, "identity_credentials", maxIdentityCredentials); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO identity_credentials(fingerprint,identity_id,not_before,not_after) VALUES(?,?,?,?)", fp, id, before, after); err != nil {
			return errIdentity
		}
		action := "identity.enrolled"
		actor := id
		if old.Valid {
			action = "credential.rotated"
			actor = id
			if _, err = tx.ExecContext(ctx, "UPDATE identity_credentials SET revoked_at=? WHERE fingerprint=?", now.Unix(), old.String); err != nil {
				return err
			}
		}
		if _, err = tx.ExecContext(ctx, "UPDATE identities SET state='active' WHERE id=?", id); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE identity_invitations SET consumed=1 WHERE token_hash=?", hash); err != nil {
			return err
		}
		return addIdentityEvent(ctx, tx, actor, id, action, now, false)
	})
	if err != nil {
		return access.Principal{}, err
	}
	if denied {
		return access.Principal{}, errIdentity
	}
	return p, nil
}

// RevokeIdentity is the explicit local controller-owner operation.
func (s *Store) RevokeIdentity(ctx context.Context, id string, now time.Time) error {
	if !validID(id) || !validTime(now) {
		return errIdentity
	}
	return s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		return s.revokeIdentityTx(ctx, tx, id, "local-admin", now)
	})
}

// RevokeIdentityAuthorized takes a principal already verified by the server.
// bootstrap MUST originate from the private configuration, never JSON. Managed
// administrators are rechecked inside the same write transaction.
func (s *Store) RevokeIdentityAuthorized(ctx context.Context, id string, actor access.Principal, fp string, bootstrap bool, now time.Time) error {
	if !validID(id) || !validTime(now) || !validFingerprint(fp) || actor.ID == "local-admin" || !actor.Allows(access.ManageIdentities, access.Scope{}) {
		return errIdentity
	}
	return s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if !bootstrap {
			current, err := authenticateIdentity(ctx, tx, fp, now)
			if err != nil || current.ID != actor.ID || !current.Allows(access.ManageIdentities, access.Scope{}) {
				return errIdentity
			}
			// Console accounts have their own way with a second factor.
			var account int
			if s.schema >= 21 && (tx.QueryRowContext(ctx, "SELECT count(*) FROM console_accounts WHERE identity_id=?", id).Scan(&account) != nil || account != 0) {
				return errIdentity
			}
		}
		return s.revokeIdentityTx(ctx, tx, id, actor.ID, now)
	})
}

func (s *Store) revokeIdentityTx(ctx context.Context, tx *sql.Tx, id, actor string, now time.Time) error {
	_, status, err := identityPrincipal(ctx, tx, id)
	if err != nil {
		return err
	}
	if status == "revoked" {
		return nil
	}
	if _, err = tx.ExecContext(ctx, "UPDATE identities SET state='revoked',revoked_at=?,revoked_by=? WHERE id=?", now.Unix(), actor, id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE identity_credentials SET revoked_at=? WHERE identity_id=? AND revoked_at=0", now.Unix(), id); err != nil {
		return err
	}
	s.revoking = append(s.revoking, id)
	return addIdentityEvent(ctx, tx, actor, id, "identity.revoked", now, true)
}

type IdentityEvent = auditwire.IdentityEvent

type IdentityRevocation struct {
	ID    string `json:"id"`
	At    int64  `json:"at"`
	Actor string `json:"actor"`
}
type IdentityAudit struct {
	Events      []IdentityEvent      `json:"events"`
	Revocations []IdentityRevocation `json:"revocations"`
	Denied      int64                `json:"denied"`
	LastDenied  int64                `json:"last_denied"`
}

// IdentityAudit returns the newest entries, oldest first. IdentityAuditPage
// reaches the earlier ones.
func (s *Store) IdentityAudit(ctx context.Context) (IdentityAudit, error) {
	out, _, err := s.IdentityAuditPage(ctx, AuditQuery{Limit: maxAuditRead})
	slices.Reverse(out.Events)
	return out, err
}

// IdentityAuditPage returns the selected entries, newest first, and how many
// match in total.
func (s *Store) IdentityAuditPage(ctx context.Context, q AuditQuery) (IdentityAudit, int, error) {
	if !q.valid() {
		return IdentityAudit{}, 0, errIdentity
	}
	total := 0
	result := IdentityAudit{Events: []IdentityEvent{}, Revocations: []IdentityRevocation{}}
	err := s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		before := q.Before
		if before == 0 {
			before = auditwire.MaxSequence + 1
		}
		const match = " FROM identity_events WHERE seq<? AND (?='' OR substr(subject,1,length(?))=?)"
		if err := tx.QueryRowContext(ctx, "SELECT count(*)"+match, before, q.Prefix, q.Prefix, q.Prefix).Scan(&total); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, "SELECT seq,occurred,actor,subject,action"+match+" ORDER BY seq DESC LIMIT ? OFFSET ?", before, q.Prefix, q.Prefix, q.Prefix, q.Limit, q.Skip)
		if err != nil {
			return err
		}
		for rows.Next() {
			var v IdentityEvent
			if err = rows.Scan(&v.Sequence, &v.Occurred, &v.Actor, &v.Subject, &v.Action); err != nil {
				break
			}
			result.Events = append(result.Events, v)
		}
		rowErr := rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		if rowErr != nil {
			return errIdentity
		}
		rows, err = tx.QueryContext(ctx, "SELECT id,revoked_at,revoked_by FROM identities WHERE state='revoked' ORDER BY id LIMIT 257")
		if err != nil {
			return err
		}
		for rows.Next() {
			var v IdentityRevocation
			if err = rows.Scan(&v.ID, &v.At, &v.Actor); err != nil {
				break
			}
			result.Revocations = append(result.Revocations, v)
		}
		rowErr = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		if rowErr != nil || len(result.Revocations) > maxIdentities {
			return errIdentity
		}
		return tx.QueryRowContext(ctx, "SELECT count,last_at FROM identity_denials WHERE id=1").Scan(&result.Denied, &result.LastDenied)
	})
	if err != nil {
		return IdentityAudit{}, 0, err
	}
	return result, total, nil
}

// CheckBootstrapBindings prevents static fallback from resurrecting a managed
// identity. It includes pending/expired grants and revoked historical entries.
func (s *Store) CheckBootstrapBindings(ctx context.Context, bindings map[string]access.Principal) error {
	return s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		for fp, p := range bindings {
			var count int
			if err := tx.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM identities WHERE id=?) + (SELECT count(*) FROM identity_credentials WHERE fingerprint=?) + (SELECT count(*) FROM identity_invitations WHERE fingerprint=?)`, p.ID, fp, fp).Scan(&count); err != nil || count != 0 {
				return errors.New("static and managed identity bindings overlap")
			}
		}
		return nil
	})
}

// AgentCredentialsExpiring counts active agent identities whose credential has
// less than a twelfth of its lifetime left, including expired ones: two hours
// of a day, two and a half days of 30 (#105, stage 4: expiry warning). It
// reveals no fingerprints.
func (s *Store) AgentCredentialsExpiring(ctx context.Context, now time.Time) (int, error) {
	if !validTime(now) {
		return 0, errIdentity
	}
	var n int
	err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM identities i WHERE i.state='active' AND i.role='agent' AND coalesce((SELECT max(not_after-(not_after-not_before)/12) FROM identity_credentials c WHERE c.identity_id=i.id AND c.revoked_at=0),0) < ?", now.Unix()).Scan(&n)
	if err != nil {
		return 0, errIdentity
	}
	return n, nil
}
