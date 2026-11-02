package restic

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"ur-backupos/internal/state"
)

// recoverCatalogs inventories every owned record before the shared adapter
// barrier opens. Missing success evidence is never reconstructed from status.
func (a *Adapter) recoverCatalogs(ctx context.Context, known map[string]state.Claim) error {
	root := filepath.Join(a.config.RuntimeDirectory, "catalogs")
	if !a.catalogProfile() {
		if _, err := os.Lstat(root); !os.IsNotExist(err) {
			return ErrUncertain
		}
		return nil
	}
	a.catalogMu.Lock()
	defer a.catalogMu.Unlock()
	if err := a.sweepCatalogsLocked(ctx, known, time.Now().UTC(), false); err != nil {
		return err
	}
	if err := a.catalogQuota(0); err != nil {
		return err
	}
	entries, err := boundedEntries(root, maxOperations)
	if err != nil {
		return err
	}
	committed := map[string]bool{}
	for _, entry := range entries {
		if ctx.Err() != nil {
			return ErrUnavailable
		}
		if !entry.IsDir() || !randomID(entry.Name()) {
			return ErrUncertain
		}
		proof, err := readCatalogJournal(ctx, filepath.Join(root, entry.Name()))
		if err != nil {
			return err
		}
		record := proof.request.Request
		c, ok := known[record.JobID]
		if !ok || c.Kind != state.CatalogJob || c.PolicyID != record.PolicyID || record.ExecutionID != entry.Name() || record.Attempt > c.Attempt && !(proof.result != nil && proof.result.Status == "deferred" && c.State == "queued" && c.ExecutionID == "" && record.Attempt == c.Attempt+1) {
			return ErrUncertain
		}
		intent, destination, err := a.catalogDestination(ctx, c)
		if err != nil {
			return err
		}
		b := a.bindings[c.PolicyID]
		historical := c
		historical.ExecutionID = record.ExecutionID
		historical.Attempt = record.Attempt
		if proof.request != a.makeCatalogRequest(b, historical, intent) || destination.Check() != nil {
			return ErrUncertain
		}
		current := c.ExecutionID == record.ExecutionID && c.Attempt == record.Attempt
		if proof.retired != nil {
			if !catalogRetirementAuthority(c, proof) || proof.retired.StateDigest != catalogTerminalDigest(c) {
				return ErrUncertain
			}
		}
		if proof.result == nil {
			if !current || c.Reference != "" || c.State != "running" && c.State != "reconciling" {
				return ErrUncertain
			}
		} else {
			if !a.catalogPointBound(ctx, b, intent, *proof.result) {
				return ErrUncertain
			}
			if proof.result.Status == "committed" {
				if !current || proof.payload == nil && proof.retired == nil || c.State != "succeeded" && c.State != "running" && c.State != "reconciling" || c.Reference != "" && c.Reference != objectDigest(*proof.result) {
					return ErrUncertain
				}
				committed[c.ID] = true
			} else if current && c.Reference != "" {
				return ErrUncertain
			}
		}
	}
	for _, c := range known {
		if c.Kind == state.CatalogJob && c.State == "succeeded" && !committed[c.ID] {
			return ErrUncertain
		}
	}
	return a.sweepCatalogsLocked(ctx, known, time.Now().UTC(), true)
}
