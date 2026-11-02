package restic

import (
	"context"
	"time"

	"ur-backupos/internal/state"
)

// CatalogDirectory reads a completed private metadata result under current
// RestoreNew rights. It starts no engine and grants no restore authority.
// Public transport and automatic retention require separate qualification.
func (a *Adapter) CatalogDirectory(ctx context.Context, caller state.VaultCaller, id, directory string, offset int) (RestoreDirectoryPage, error) {
	empty := RestoreDirectoryPage{}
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
	if current.Kind != state.CatalogJob || current.State != "succeeded" || !digestID(current.Reference) {
		return empty, ErrUnavailable
	}
	intent, destination, err := a.catalogDestination(ctx, current)
	if err != nil || intent != authorized {
		return empty, ErrUnavailable
	}
	a.catalogMu.Lock()
	defer a.catalogMu.Unlock()
	proof, err := readCatalogJournal(ctx, catalogPath(a.config.RuntimeDirectory, current.ExecutionID))
	if err == nil && proof.retired != nil {
		return empty, ErrUnavailable
	}
	if err != nil || proof.result == nil || proof.payload == nil || proof.result.Status != "committed" || current.Reference != objectDigest(*proof.result) || proof.request != a.makeCatalogRequest(a.bindings[current.PolicyID], current, intent) || !a.catalogPointBoundMode(ctx, a.bindings[current.PolicyID], intent, *proof.result, false) {
		return empty, ErrUncertain
	}
	if !catalogResultFresh(*proof.result, time.Now().UTC()) {
		return empty, ErrUnavailable
	}
	page, err := proof.payload.page(ctx, directory, offset)
	if err != nil {
		return empty, err
	}
	fresh, err := a.config.Store.CatalogRequest(ctx, caller, id)
	if err != nil || fresh != intent || destination.Check() != nil {
		return empty, ErrUnavailable
	}
	return page, nil
}

func catalogResultFresh(result catalogResultRecord, now time.Time) bool {
	if result.Status != "committed" || result.Created <= 0 || result.Created > 253402300799 || now.IsZero() {
		return false
	}
	created := time.Unix(result.Created, 0).UTC()
	return !now.Before(created) && now.Before(created.Add(catalogMaxAge))
}
