package state

import (
	"context"
	"database/sql"
	"ur-backupos/internal/access"
	"ur-backupos/internal/literalpaths"
	"ur-backupos/internal/restorebinding"
)

// RestorePreview describes requested metadata only. It neither authenticates
// native contents nor grants target creation, plaintext access or execution.
// Private roots, fingerprints and snapshot references deliberately stay out.
type RestorePreview struct {
	PointJobID    string   `json:"point_job_id"`
	PolicyID      string   `json:"policy_id"`
	SourceID      string   `json:"source_id"`
	RepositoryID  string   `json:"repository_id"`
	DestinationID string   `json:"destination_id"`
	Paths         []string `json:"paths"`
}

func restoreActive(ctx context.Context, tx *sql.Tx) error {
	var pending int
	if tx.QueryRowContext(ctx, "SELECT coalesce(max(recovery_pending),0) FROM vault_config").Scan(&pending) != nil || pending != 0 {
		return errRestoreRequest
	}
	return nil
}

// restorePointSelection is shared by preview and the final write transaction.
// Binding scope comes from immutable private configuration, never request DTOs.
func restorePointSelection(ctx context.Context, tx *sql.Tx, p access.Principal, point string, b restorebinding.Binding) (string, error) {
	var source, repo, policy, kind, status, reference string
	if !b.Valid() || tx.QueryRowContext(ctx, "SELECT p.source_id,p.target_id,j.policy_id,r.kind,r.state,r.backend_ref FROM jobs j JOIN job_runs r ON r.job_id=j.id JOIN policies p ON p.id=j.policy_id WHERE j.id=?", point).Scan(&source, &repo, &policy, &kind, &status, &reference) != nil || policy != b.PolicyID() || kind != "backup" || status != "succeeded" || !validFingerprint(reference) || source != b.SourceID() || repo != b.RepositoryID() || !p.Allows(access.RestoreNew, access.Scope{SourceID: source, RepositoryIDs: []string{repo}}) || b.Check() != nil {
		return "", errRestoreRequest
	}
	return reference, nil
}
func (s *Store) prepareRestoreSelection(ctx context.Context, c VaultCaller, point string, paths []string, b restorebinding.Binding) (RestoreRequest, error) {
	canonical, err := literalpaths.CanonicalPaths(paths)
	if err != nil || !validID(point) || !b.Valid() {
		return RestoreRequest{}, errRestoreRequest
	}
	var request RestoreRequest
	err = s.vaultOperationGuarded(ctx, c, "metadata.read", "", restoreActive, func(ctx context.Context, tx *sql.Tx, p access.Principal) error {
		reference, err := restorePointSelection(ctx, tx, p, point, b)
		if err != nil {
			return err
		}
		request = RestoreRequest{PolicyID: b.PolicyID(), PointJobID: point, PointReference: reference, DestinationID: b.ID(), DestinationDigest: b.Fingerprint(), Paths: canonical}
		return nil
	})
	if err != nil {
		return RestoreRequest{}, errRestoreRequest
	}
	return request, nil
}
func (s *Store) PreviewRestoreSelection(ctx context.Context, c VaultCaller, point string, paths []string, b restorebinding.Binding) (RestorePreview, error) {
	r, err := s.prepareRestoreSelection(ctx, c, point, paths, b)
	if err != nil {
		return RestorePreview{}, errRestoreRequest
	}
	return RestorePreview{PointJobID: r.PointJobID, PolicyID: r.PolicyID, SourceID: b.SourceID(), RepositoryID: b.RepositoryID(), DestinationID: r.DestinationID, Paths: r.Paths}, nil
}

// CreateRestoreSelection derives private authority anew and delegates the sole
// write/queue/audit boundary to CreateRestoreRequest. No preview token is used.
func (s *Store) CreateRestoreSelection(ctx context.Context, c VaultCaller, id, point string, paths []string, b restorebinding.Binding) error {
	if !validID(id) || id == point {
		return errRestoreRequest
	}
	r, err := s.prepareRestoreSelection(ctx, c, point, paths, b)
	if err != nil {
		return errRestoreRequest
	}
	r.ID = id
	return s.CreateRestoreRequest(ctx, c, r, b)
}
