package state

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"time"

	"ur-backupos/internal/access"
)

var errPruneRequest = errors.New("prune request unavailable")

const maxPruneWindow = 10 * 365 * 24 * time.Hour

// PruneRequest is the private durable intent for one queued prune job with
// the retention parameters its execution must apply. The request is a durable
// admission record, never a deletion permission.
type PruneRequest struct {
	ID, PolicyID string
	Window       time.Duration
	KeepLast     int
	Created      time.Time
}

func (r PruneRequest) valid() bool {
	return validID(r.ID) && validID(r.PolicyID) && r.Window >= time.Minute && r.Window <= maxPruneWindow && r.KeepLast >= 0 && (r.Created.IsZero() || validTime(r.Created))
}

func readPruneRequest(ctx context.Context, db schemaReader, id string) (PruneRequest, error) {
	var r PruneRequest
	var window, keep, created int64
	err := db.QueryRowContext(ctx, "SELECT p.job_id,j.policy_id,p.window_seconds,p.keep_last,p.created FROM prune_requests p JOIN jobs j ON j.id=p.job_id WHERE p.job_id=?", id).Scan(&r.ID, &r.PolicyID, &window, &keep, &created)
	if err != nil {
		return r, err
	}
	r.Window = time.Duration(window) * time.Second
	r.KeepLast = int(keep)
	r.Created = time.Unix(created, 0).UTC()
	if !r.valid() {
		return PruneRequest{}, errPruneRequest
	}
	return r, nil
}

// CreatePruneRequest atomically admits one queued prune job with its
// retention parameters over the shared owner: the current rights are
// re-checked in the write transaction, the recovery gate blocks mutation and
// the policy must exist. The committed audit event is part of the same
// transaction. The request is a durable admission record, never a deletion
// permission.
func (s *Store) CreatePruneRequest(ctx context.Context, c VaultCaller, id, policyID string, window time.Duration, keepLast int) error {
	if s.schema < 16 || !validID(id) || !validID(policyID) {
		return errPruneRequest
	}
	return s.vaultOperation(ctx, c, "retention.requested", id, func(ctx context.Context, tx *sql.Tx, p access.Principal) error {
		if !p.Allows(access.ManageConfiguration, access.Scope{}) {
			return errPruneRequest
		}
		var pending int
		if tx.QueryRowContext(ctx, "SELECT coalesce(max(recovery_pending),0) FROM vault_config").Scan(&pending) != nil || pending != 0 {
			return errPruneRequest
		}
		if window < time.Minute || window > maxPruneWindow || keepLast < 0 {
			return errPruneRequest
		}
		var count int
		if tx.QueryRowContext(ctx, "SELECT count(*) FROM policies WHERE id=?", policyID).Scan(&count) != nil || count != 1 {
			return errPruneRequest
		}
		existing, err := readPruneRequest(ctx, tx, id)
		if err == nil {
			probe := PruneRequest{ID: id, PolicyID: policyID, Window: window, KeepLast: keepLast}
			existing.Created = time.Time{}
			if !reflect.DeepEqual(existing, probe) {
				return errPruneRequest
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return errPruneRequest
		}
		if tx.QueryRowContext(ctx, "SELECT count(*) FROM jobs WHERE id=?", id).Scan(&count) != nil || count != 0 {
			return errPruneRequest
		}
		if err := enqueueTx(ctx, tx, Job{ID: id, PolicyID: policyID, Kind: "prune", State: "queued"}); err != nil {
			return err
		}
		created := time.Now().UTC()
		if !validTime(created) {
			return errPruneRequest
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO prune_requests(job_id,policy_id,window_seconds,keep_last,created) VALUES(?,?,?,?,?)", id, policyID, int64(window/time.Second), keepLast, created.Unix())
		return err
	})
}

// PruneRequest reads one durable prune request with fresh rights. The job
// must exist with the prune kind; the reader grants no deletion permission.
func (s *Store) PruneRequest(ctx context.Context, c VaultCaller, id string) (PruneRequest, error) {
	if s.schema < 16 || !validID(id) {
		return PruneRequest{}, errPruneRequest
	}
	var out PruneRequest
	err := s.vaultOperation(ctx, c, "metadata.read", "", func(ctx context.Context, tx *sql.Tx, p access.Principal) error {
		r, err := readPruneRequest(ctx, tx, id)
		if err != nil {
			return errPruneRequest
		}
		var kind string
		if tx.QueryRowContext(ctx, "SELECT r.kind FROM jobs j JOIN job_runs r ON r.job_id=j.id WHERE j.id=?", id).Scan(&kind) != nil || kind != "prune" {
			return errPruneRequest
		}
		if !p.Allows(access.ManageConfiguration, access.Scope{}) {
			return errPruneRequest
		}
		out = r
		return nil
	})
	if err != nil {
		return PruneRequest{}, errPruneRequest
	}
	return out, nil
}
