package state

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"time"
	"ur-backupos/internal/access"
	"ur-backupos/internal/literalpaths"
	"ur-backupos/internal/restorebinding"
	"ur-backupos/internal/strictjson"
)

const restoreRequestTable = `CREATE TABLE restore_requests (
 job_id TEXT PRIMARY KEY NOT NULL REFERENCES job_runs(job_id) ON DELETE RESTRICT,
 point_job_id TEXT NOT NULL REFERENCES job_runs(job_id) ON DELETE RESTRICT,
 point_reference TEXT NOT NULL CHECK(length(point_reference)=64 AND point_reference NOT GLOB '*[^a-f0-9]*'),
 destination_id TEXT NOT NULL CHECK(length(destination_id) BETWEEN 1 AND 64 AND destination_id GLOB '[a-z0-9]*' AND destination_id NOT GLOB '*[^a-z0-9_-]*'),
 destination_digest TEXT NOT NULL CHECK(length(destination_digest)=64 AND destination_digest NOT GLOB '*[^a-f0-9]*'),
 selection BLOB NOT NULL CHECK(length(selection) BETWEEN 1 AND 32768),
 created INTEGER NOT NULL CHECK(created>0)
) STRICT`

var errRestoreRequest = errors.New("restore request unavailable")

// RestoreRequest is durable intent, not independent backend qualification,
// target-creation authority, plaintext permission or a restore completion.
type RestoreRequest struct {
	ID                string    `json:"id"`
	PolicyID          string    `json:"policy_id"`
	PointJobID        string    `json:"point_job_id"`
	PointReference    string    `json:"point_reference"`
	DestinationID     string    `json:"destination_id"`
	DestinationDigest string    `json:"destination_digest"`
	Paths             []string  `json:"paths"`
	Created           time.Time `json:"created"`
}

func (r RestoreRequest) valid() bool {
	if !validID(r.ID) || !validID(r.PolicyID) || !validID(r.PointJobID) || r.ID == r.PointJobID || !validFingerprint(r.PointReference) || !validID(r.DestinationID) || !validFingerprint(r.DestinationDigest) {
		return false
	}
	paths, err := literalpaths.CanonicalPaths(r.Paths)
	return err == nil && reflect.DeepEqual(paths, r.Paths) && (r.Created.IsZero() || validTime(r.Created))
}
func readRestoreRequest(ctx context.Context, db schemaReader, id string) (RestoreRequest, error) {
	var r RestoreRequest
	var raw []byte
	var stamp int64
	err := db.QueryRowContext(ctx, "SELECT r.job_id,j.policy_id,r.point_job_id,r.point_reference,r.destination_id,r.destination_digest,r.selection,r.created FROM restore_requests r JOIN jobs j ON j.id=r.job_id WHERE r.job_id=?", id).Scan(&r.ID, &r.PolicyID, &r.PointJobID, &r.PointReference, &r.DestinationID, &r.DestinationDigest, &raw, &stamp)
	if err != nil {
		return r, err
	}
	r.Created = time.Unix(stamp, 0).UTC()
	if strictjson.Decode(raw, &r.Paths) != nil || !r.valid() {
		return RestoreRequest{}, errRestoreRequest
	}
	return r, nil
}

// CreateRestoreRequest reauthenticates in the write transaction and binds a new
// common restore job atomically to intent and sanitized audit. Binding values
// come only from private profiles, never JSON. Only the private destination profile is rechecked; no target creation or native execution occurs.
// Identical retries retain the same job/intent and record another accepted audit.
func (s *Store) CreateRestoreRequest(ctx context.Context, c VaultCaller, r RestoreRequest, b restorebinding.Binding) error {
	paths, err := literalpaths.CanonicalPaths(r.Paths)
	if err != nil || !r.Created.IsZero() || !b.Valid() {
		return errRestoreRequest
	}
	r.Paths = paths
	if r.DestinationDigest == "" {
		r.DestinationDigest = b.Fingerprint()
	}
	if !r.valid() || r.PolicyID != b.PolicyID() || r.DestinationID != b.ID() || r.DestinationDigest != b.Fingerprint() {
		return errRestoreRequest
	}
	return s.vaultOperationGuarded(ctx, c, "restore.requested", r.ID, func(ctx context.Context, tx *sql.Tx) error {
		var pending int
		if tx.QueryRowContext(ctx, "SELECT coalesce(max(recovery_pending),0) FROM vault_config").Scan(&pending) != nil || pending != 0 {
			return errRestoreRequest
		}
		return nil
	}, func(ctx context.Context, tx *sql.Tx, p access.Principal) error {
		var source, repo, policy, kind, status, reference string
		if tx.QueryRowContext(ctx, "SELECT p.source_id,p.target_id,j.policy_id,r.kind,r.state,r.backend_ref FROM jobs j JOIN job_runs r ON r.job_id=j.id JOIN policies p ON p.id=j.policy_id WHERE j.id=?", r.PointJobID).Scan(&source, &repo, &policy, &kind, &status, &reference) != nil || policy != r.PolicyID || kind != "backup" || status != "succeeded" || reference != r.PointReference || source != b.SourceID() || repo != b.RepositoryID() || !p.Allows(access.RestoreNew, access.Scope{SourceID: source, RepositoryIDs: []string{repo}}) || b.Check() != nil {
			return errRestoreRequest
		}
		existing, err := readRestoreRequest(ctx, tx, r.ID)
		if err == nil {
			existing.Created = time.Time{}
			if !reflect.DeepEqual(existing, r) {
				return errRestoreRequest
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return errRestoreRequest
		}
		var collision int
		if tx.QueryRowContext(ctx, "SELECT count(*) FROM jobs WHERE id=?", r.ID).Scan(&collision) != nil || collision != 0 {
			return errRestoreRequest
		}
		if err := enqueueTx(ctx, tx, Job{ID: r.ID, PolicyID: r.PolicyID, Kind: "restore", State: "queued"}); err != nil {
			return err
		}
		data, err := json.Marshal(r.Paths)
		if err != nil {
			return errRestoreRequest
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO restore_requests(job_id,point_job_id,point_reference,destination_id,destination_digest,selection,created) VALUES(?,?,?,?,?,?,?)", r.ID, r.PointJobID, r.PointReference, r.DestinationID, r.DestinationDigest, data, time.Now().UTC().Unix())
		return err
	})
}

// RestoreRequest exposes intent only through fresh object-scoped read access.
func (s *Store) RestoreRequest(ctx context.Context, c VaultCaller, id string) (RestoreRequest, error) {
	var out RestoreRequest
	if !validID(id) {
		return out, errRestoreRequest
	}
	err := s.vaultOperation(ctx, c, "metadata.read", "", func(ctx context.Context, tx *sql.Tx, p access.Principal) error {
		r, err := readRestoreRequest(ctx, tx, id)
		if err != nil {
			return errRestoreRequest
		}
		var source, repo string
		if tx.QueryRowContext(ctx, "SELECT source_id,target_id FROM policies WHERE id=?", r.PolicyID).Scan(&source, &repo) != nil || !p.Allows(access.ReadObject, access.Scope{SourceID: source, RepositoryIDs: []string{repo}}) || p.Role == access.Agent || p.Role == access.Scraper {
			return errRestoreRequest
		}
		out = r
		return nil
	})
	if err != nil {
		return RestoreRequest{}, errRestoreRequest
	}
	return out, nil
}
func migrateRestoreRequestsTx(ctx context.Context, tx *sql.Tx) error {
	for _, query := range []string{restoreRequestTable, "ALTER TABLE vault_events RENAME TO before_restore_events", tablesV11["vault_events"], "INSERT INTO vault_events SELECT * FROM before_restore_events", "DROP TABLE before_restore_events", "PRAGMA user_version=11"} {
		if _, err := tx.ExecContext(ctx, query); err != nil {
			return err
		}
	}
	return nil
}
func validateRestoreRequests(ctx context.Context, db schemaReader) error {
	rows, err := db.QueryContext(ctx, "SELECT job_id FROM restore_requests ORDER BY job_id LIMIT 4097")
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) != nil {
			rows.Close()
			return errRestoreRequest
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil || len(ids) > maxObjects {
		return errRestoreRequest
	}
	for _, id := range ids {
		r, err := readRestoreRequest(ctx, db, id)
		if err != nil {
			return errRestoreRequest
		}
		var kind, policy, pointKind, pointState, reference string
		if db.QueryRowContext(ctx, "SELECT r.kind,pj.policy_id,pr.kind,pr.state,pr.backend_ref FROM job_runs r JOIN restore_requests x ON x.job_id=r.job_id JOIN jobs pj ON pj.id=x.point_job_id JOIN job_runs pr ON pr.job_id=pj.id WHERE r.job_id=?", id).Scan(&kind, &policy, &pointKind, &pointState, &reference) != nil || kind != "restore" || policy != r.PolicyID || pointKind != "backup" || pointState != "succeeded" || reference != r.PointReference {
			return errRestoreRequest
		}
	}
	return nil
}
