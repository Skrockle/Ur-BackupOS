package state

import (
	"context"
	"errors"
	"time"

	"ur-backupos/internal/access"
)

func validateIdentities(ctx context.Context, db schemaReader) error {
	for table, limit := range map[string]int64{"identities": maxIdentities, "identity_sources": maxIdentities * 64, "identity_repositories": maxIdentities * 64, "identity_credentials": int64(maxIdentityCredentials), "identity_invitations": int64(maxIdentityInvitations), "identity_events": maxIdentityEvents, "identity_denials": 1} {
		var count int64
		if err := db.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&count); err != nil || count > limit {
			return errors.New("identity object limit exceeded")
		}
		if table == "identity_denials" && count != 1 {
			return errors.New("identity denial ledger missing")
		}
	}
	rows, err := db.QueryContext(ctx, "SELECT id,revoked_at,revoked_by FROM identities ORDER BY id LIMIT 257")
	if err != nil {
		return err
	}
	type identity struct {
		id    string
		at    int64
		actor string
	}
	var ids []identity
	for rows.Next() {
		var v identity
		if err = rows.Scan(&v.id, &v.at, &v.actor); err != nil {
			break
		}
		ids = append(ids, v)
	}
	rowErr := rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	if rowErr != nil {
		return rowErr
	}
	for _, v := range ids {
		if v.id == "local-admin" {
			return errors.New("managed identity uses reserved local actor")
		}
		p, status, err := identityPrincipal(ctx, db, v.id)
		if err != nil {
			return err
		}
		if (status == "revoked" && (v.at <= 0 || !validID(v.actor))) || (status != "revoked" && (v.at != 0 || v.actor != "")) {
			return errors.New("invalid identity revocation")
		}
		var all, active int
		if err = db.QueryRowContext(ctx, "SELECT count(*),coalesce(sum(revoked_at=0),0) FROM identity_credentials WHERE identity_id=?", v.id).Scan(&all, &active); err != nil {
			return err
		}
		if (status == "pending" && all != 0) || (status == "active" && active != 1) || (status == "revoked" && active != 0) {
			return errors.New("inconsistent identity credential state")
		}
		if p.Role == access.Agent && status != "revoked" {
			var overlap int
			if err = db.QueryRowContext(ctx, `SELECT count(*) FROM identities i WHERE i.role='agent' AND i.state!='revoked' AND i.id!=? AND (EXISTS(SELECT 1 FROM identity_sources s WHERE s.identity_id=i.id AND s.source_id=?) OR EXISTS(SELECT 1 FROM identity_repositories r WHERE r.identity_id=i.id AND r.repository_id=?))`, p.ID, p.SourceIDs[0], p.RepositoryIDs[0]).Scan(&overlap); err != nil || overlap != 0 {
				return errors.New("agent identity resources overlap")
			}
		}
	}
	rows, err = db.QueryContext(ctx, "SELECT c.not_before,c.not_after,i.role FROM identity_credentials c JOIN identities i ON i.id=c.identity_id UNION ALL SELECT c.not_before,c.not_after,i.role FROM identity_invitations c JOIN identities i ON i.id=c.identity_id")
	if err != nil {
		return err
	}
	for rows.Next() {
		var before, after int64
		var role access.Role
		if err = rows.Scan(&before, &after, &role); err != nil {
			break
		}
		longest := access.MaxLifetime
		if role == access.Agent {
			longest = access.MaxAgentLifetime
		}
		if !validTime(time.Unix(before, 0)) || !validTime(time.Unix(after, 0)) || after-before > int64(longest/time.Second) {
			err = errors.New("invalid credential validity")
			break
		}
	}
	rowErr = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	if rowErr != nil {
		return rowErr
	}
	var invalid int
	queries := []string{
		`SELECT count(*) FROM identity_invitations WHERE issued<not_before OR expires>not_after`,
		`SELECT count(*) FROM identity_invitations i JOIN identity_credentials c ON i.old_fingerprint=c.fingerprint WHERE i.expires>c.not_after`,
		`SELECT count(*) FROM identity_invitations i JOIN identity_credentials c ON i.old_fingerprint=c.fingerprint WHERE i.identity_id!=c.identity_id`,
		`SELECT count(*) FROM identity_invitations WHERE expires-issued>CASE WHEN old_fingerprint IS NULL THEN 600 ELSE 300 END`,
		`SELECT count(*) FROM identity_invitations i WHERE i.consumed=1 AND NOT EXISTS(SELECT 1 FROM identity_credentials c WHERE c.fingerprint=i.fingerprint AND c.identity_id=i.identity_id AND c.not_before=i.not_before AND c.not_after=i.not_after)`,
	}
	for _, q := range queries {
		if err = db.QueryRowContext(ctx, q).Scan(&invalid); err != nil || invalid != 0 {
			return errors.New("invalid identity invitation state")
		}
	}
	rows, err = db.QueryContext(ctx, "SELECT actor FROM identity_events")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var actor string
		if err = rows.Scan(&actor); err != nil {
			return err
		}
		if !validID(actor) {
			return errors.New("invalid identity audit actor")
		}
	}
	return rows.Err()
}
