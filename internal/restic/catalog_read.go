package restic

import (
	"context"
	"time"

	"ur-backupos/internal/state"
)

// CatalogView contains only public identifiers, lifecycle observations and
// sanitized directory data. It grants no restore/start or secret authority.
type CatalogView struct {
	ID            string                `json:"id"`
	PointJobID    string                `json:"point_job_id"`
	DestinationID string                `json:"destination_id"`
	Status        string                `json:"status"`
	Requested     time.Time             `json:"requested"`
	PointTime     *time.Time            `json:"point_time,omitempty"`
	Completed     *time.Time            `json:"completed,omitempty"`
	Expires       *time.Time            `json:"expires,omitempty"`
	Directory     *RestoreDirectoryPage `json:"directory,omitempty"`
}

func (a *Adapter) CatalogDirectory(ctx context.Context, caller state.VaultCaller, id, directory string, offset int) (RestoreDirectoryPage, error) {
	view, err := a.CatalogResult(ctx, caller, id, &directory, offset)
	if err != nil {
		return RestoreDirectoryPage{}, err
	}
	if view.Status != "available" || view.Directory == nil {
		return RestoreDirectoryPage{}, ErrUnavailable
	}
	return *view.Directory, nil
}

// CatalogResult shares current authorization and evidence checks for status and
// optional directory projection. A nil directory requests status only.
func (a *Adapter) CatalogResult(ctx context.Context, caller state.VaultCaller, id string, directory *string, offset int) (CatalogView, error) {
	empty := CatalogView{}
	if directory == nil && offset != 0 || directory != nil && (!validCatalogPath(*directory) || offset < 0 || offset > maxRestoreEntries) {
		return empty, ErrProtocol
	}

	ctx, leave, err := a.enter(ctx)
	if err != nil {
		return empty, err
	}
	defer leave()
	a.mu.Lock()
	ready := a.recovered && !a.closed && len(a.uncertain) == 0
	a.mu.Unlock()
	if !ready || !a.catalogProfile() {
		return empty, ErrUnavailable
	}
	authorized, err := a.config.Store.CatalogRequest(ctx, caller, id)
	if err != nil {
		return empty, ErrUnavailable
	}
	inventory, err := a.config.Store.Inventory(ctx)
	if err != nil {
		return empty, ErrUnavailable
	}
	var current state.Claim
	for _, c := range inventory {
		if c.ID == id {
			current = c
			break
		}
	}
	if current.Kind != state.CatalogJob {
		return empty, ErrUnavailable
	}
	intent, destination, err := a.catalogDestination(ctx, current)
	if err != nil || intent != authorized {
		return empty, ErrUnavailable
	}
	view := CatalogView{ID: id, PointJobID: intent.PointJobID, DestinationID: intent.DestinationID, Status: current.State, Requested: intent.Created}
	if current.State != "succeeded" {
		if current.State != "queued" && current.State != "running" && current.State != "reconciling" && current.State != "failed" {
			return empty, ErrUncertain
		}
		fresh, err := a.config.Store.CatalogRequest(ctx, caller, id)
		if err != nil || fresh != intent || destination.Check() != nil {
			return empty, ErrUnavailable
		}
		return view, nil
	}
	if !digestID(current.Reference) {
		return empty, ErrUncertain
	}
	a.catalogMu.Lock()
	defer a.catalogMu.Unlock()
	proof, err := readCatalogJournal(ctx, catalogPath(a.config.RuntimeDirectory, current.ExecutionID))
	if err != nil || proof.result == nil || proof.payload == nil && proof.retired == nil || proof.result.Status != "committed" || current.Reference != objectDigest(*proof.result) || proof.retired != nil && proof.retired.StateDigest != catalogTerminalDigest(current) || proof.request != a.makeCatalogRequest(a.bindings[current.PolicyID], current, intent) || !a.catalogPointBoundMode(ctx, a.bindings[current.PolicyID], intent, *proof.result, false) {
		return empty, ErrUncertain
	}
	pointTime := proof.result.SnapshotTime.UTC()
	completed := time.Unix(proof.result.Created, 0).UTC()
	expires := completed.Add(catalogMaxAge)
	view.PointTime = &pointTime
	view.Completed = &completed
	view.Expires = &expires
	view.Status = "available"
	now := time.Now().UTC()
	if proof.retired != nil || !now.Before(expires) {
		view.Status = "expired"
	} else if now.Before(completed) {
		view.Status = "unavailable"
	} else if directory != nil {
		page, err := proof.payload.page(ctx, *directory, offset)
		if err != nil {
			return empty, err
		}
		view.Directory = &page
	}
	fresh, err := a.config.Store.CatalogRequest(ctx, caller, id)
	if err != nil || fresh != intent || destination.Check() != nil {
		return empty, ErrUnavailable
	}
	return view, nil
}

func catalogResultFresh(result catalogResultRecord, now time.Time) bool {
	if result.Status != "committed" || result.Created <= 0 || result.Created > 253402300799 || now.IsZero() {
		return false
	}
	created := time.Unix(result.Created, 0).UTC()
	return !now.Before(created) && now.Before(created.Add(catalogMaxAge))
}
