package state

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"time"
	"ur-backupos/internal/access"
	"ur-backupos/internal/restorebinding"
)

const CatalogJob = "catalog"
const catalogRequestTable = `CREATE TABLE catalog_requests (
 job_id TEXT PRIMARY KEY NOT NULL REFERENCES job_runs(job_id) ON DELETE RESTRICT,
 point_job_id TEXT NOT NULL REFERENCES job_runs(job_id) ON DELETE RESTRICT,
 point_reference TEXT NOT NULL CHECK(length(point_reference)=64 AND point_reference NOT GLOB '*[^a-f0-9]*'),
 destination_id TEXT NOT NULL CHECK(length(destination_id) BETWEEN 1 AND 64 AND destination_id GLOB '[a-z0-9]*' AND destination_id NOT GLOB '*[^a-z0-9_-]*'),
 destination_digest TEXT NOT NULL CHECK(length(destination_digest)=64 AND destination_digest NOT GLOB '*[^a-f0-9]*'),
 created INTEGER NOT NULL CHECK(created>0)
) STRICT`

var errCatalogRequest = errors.New("catalog request unavailable")

// CatalogRequest is private durable intent. Network responses must not expose
// its reference/digest. It grants no secret, native read, target or completion.
type CatalogRequest struct {
	ID, PolicyID, PointJobID, PointReference, DestinationID, DestinationDigest string
	Created                                                                    time.Time
}

func (r CatalogRequest) valid() bool {
	return validID(r.ID) && validID(r.PolicyID) && validID(r.PointJobID) && r.ID != r.PointJobID && validFingerprint(r.PointReference) && validID(r.DestinationID) && validFingerprint(r.DestinationDigest) && (r.Created.IsZero() || validTime(r.Created))
}
func readCatalogRequest(ctx context.Context, db schemaReader, id string) (CatalogRequest, error) {
	var r CatalogRequest
	var stamp int64
	err := db.QueryRowContext(ctx, "SELECT c.job_id,j.policy_id,c.point_job_id,c.point_reference,c.destination_id,c.destination_digest,c.created FROM catalog_requests c JOIN jobs j ON j.id=c.job_id WHERE c.job_id=?", id).Scan(&r.ID, &r.PolicyID, &r.PointJobID, &r.PointReference, &r.DestinationID, &r.DestinationDigest, &stamp)
	if err != nil {
		return r, err
	}
	r.Created = time.Unix(stamp, 0).UTC()
	if !r.valid() {
		return CatalogRequest{}, errCatalogRequest
	}
	return r, nil
}
func catalogPointMatches(ctx context.Context, db schemaReader, r CatalogRequest) bool {
	var policy, kind, status, reference string
	return db.QueryRowContext(ctx, "SELECT j.policy_id,b.kind,b.state,b.backend_ref FROM jobs j JOIN job_runs b ON b.job_id=j.id WHERE j.id=?", r.PointJobID).Scan(&policy, &kind, &status, &reference) == nil && policy == r.PolicyID && kind == "backup" && status == "succeeded" && reference == r.PointReference
}
func (s *Store) CreateCatalogRequest(ctx context.Context, c VaultCaller, id, point string, b restorebinding.Binding) error {
	if s.schema < 13 || !validID(id) || !validID(point) || id == point || !b.Valid() {
		return errCatalogRequest
	}
	return s.vaultOperationGuarded(ctx, c, "catalog.requested", id, restoreActive, func(ctx context.Context, tx *sql.Tx, p access.Principal) error {
		reference, err := restorePointSelection(ctx, tx, p, point, b)
		if err != nil {
			return errCatalogRequest
		}
		r := CatalogRequest{ID: id, PolicyID: b.PolicyID(), PointJobID: point, PointReference: reference, DestinationID: b.ID(), DestinationDigest: b.Fingerprint()}
		if !r.valid() {
			return errCatalogRequest
		}
		existing, err := readCatalogRequest(ctx, tx, id)
		if err == nil {
			existing.Created = time.Time{}
			if !reflect.DeepEqual(existing, r) {
				return errCatalogRequest
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return errCatalogRequest
		}
		var count int
		if tx.QueryRowContext(ctx, "SELECT count(*) FROM jobs WHERE id=?", id).Scan(&count) != nil || count != 0 {
			return errCatalogRequest
		}
		if err := enqueueTx(ctx, tx, Job{ID: id, PolicyID: r.PolicyID, Kind: CatalogJob, State: "queued"}); err != nil {
			return err
		}
		created := time.Now().UTC()
		if !validTime(created) {
			return errCatalogRequest
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO catalog_requests(job_id,point_job_id,point_reference,destination_id,destination_digest,created) VALUES(?,?,?,?,?,?)", r.ID, r.PointJobID, r.PointReference, r.DestinationID, r.DestinationDigest, created.Unix())
		return err
	})
}
func (s *Store) CatalogRequest(ctx context.Context, c VaultCaller, id string) (CatalogRequest, error) {
	if s.schema < 13 || !validID(id) {
		return CatalogRequest{}, errCatalogRequest
	}
	var out CatalogRequest
	err := s.vaultOperationGuarded(ctx, c, "metadata.read", "", restoreActive, func(ctx context.Context, tx *sql.Tx, p access.Principal) error {
		r, err := readCatalogRequest(ctx, tx, id)
		if err != nil || !catalogPointMatches(ctx, tx, r) {
			return errCatalogRequest
		}
		var source, repo string
		if tx.QueryRowContext(ctx, "SELECT source_id,target_id FROM policies WHERE id=?", r.PolicyID).Scan(&source, &repo) != nil || !p.Allows(access.RestoreNew, access.Scope{SourceID: source, RepositoryIDs: []string{repo}}) {
			return errCatalogRequest
		}
		out = r
		return nil
	})
	if err != nil {
		return CatalogRequest{}, errCatalogRequest
	}
	return out, nil
}
func validateCatalogRequests(ctx context.Context, db schemaReader) error {
	rows, err := db.QueryContext(ctx, "SELECT j.id,b.kind,b.state,b.backend_ref FROM jobs j JOIN job_runs b ON b.job_id=j.id LEFT JOIN catalog_requests c ON c.job_id=j.id WHERE b.kind='catalog' OR c.job_id IS NOT NULL ORDER BY j.id LIMIT ?", maxJobs+1)
	if err != nil {
		return err
	}
	type item struct{ id, kind, status, ref string }
	var items []item
	for rows.Next() {
		var v item
		if rows.Scan(&v.id, &v.kind, &v.status, &v.ref) != nil {
			rows.Close()
			return errCatalogRequest
		}
		items = append(items, v)
	}
	err = rows.Err()
	rows.Close()
	if err != nil || len(items) > maxJobs {
		return errCatalogRequest
	}
	for _, v := range items {
		r, err := readCatalogRequest(ctx, db, v.id)
		if err != nil || v.kind != CatalogJob || !catalogPointMatches(ctx, db, r) || (v.ref != "" && !validFingerprint(v.ref)) {
			return errCatalogRequest
		}
	}
	return nil
}
