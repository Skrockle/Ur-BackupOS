package restic

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"time"

	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/state"
)

// The complete marker records logical retirement before physical cache cleanup.
// It is private local audit evidence, not an immutable proof against root.
type catalogRetirementRecord struct {
	Format        int    `json:"format"`
	Actor         string `json:"actor"`
	RequestDigest string `json:"request_digest"`
	ResultDigest  string `json:"result_digest"`
	PayloadDigest string `json:"payload_digest"`
	PayloadBytes  int    `json:"payload_bytes"`
	StateDigest   string `json:"state_digest"`
	Expires       int64  `json:"expires"`
	Marked        int64  `json:"marked"`
}

func catalogTerminalDigest(c state.Claim) string {
	return objectDigest(struct {
		JobID, PolicyID, Kind, State, ExecutionID, Reference string
		Attempt                                              int
	}{c.ID, c.PolicyID, c.Kind, c.State, c.ExecutionID, c.Reference, c.Attempt})
}
func catalogRetirementAuthority(c state.Claim, p catalogEvidence) bool {
	if !validCatalogRequest(p.request) || !randomID(c.ExecutionID) || c.State == "failed" && c.Reference != "" || c.State == "succeeded" && !digestID(c.Reference) || c.Kind != state.CatalogJob || c.State != "succeeded" && c.State != "failed" || p.result == nil || p.request.Request.JobID != c.ID || p.request.Request.PolicyID != c.PolicyID || p.request.Request.Attempt > c.Attempt {
		return false
	}
	r := p.request.Request
	if p.result.Status == "committed" {
		return c.State == "succeeded" && r.ExecutionID == c.ExecutionID && r.Attempt == c.Attempt && c.Reference == objectDigest(*p.result)
	}
	if p.result.Status != "absent" {
		return false
	}
	return r.Attempt < c.Attempt || c.State == "failed" && r.Attempt == c.Attempt && r.ExecutionID == c.ExecutionID
}
func makeCatalogRetirement(request catalogRequestRecord, result catalogResultRecord, c state.Claim, payloadDigest string, payloadBytes int, now time.Time) catalogRetirementRecord {
	return catalogRetirementRecord{Format: 1, Actor: "local-admin", RequestDigest: objectDigest(request), ResultDigest: objectDigest(result), PayloadDigest: payloadDigest, PayloadBytes: payloadBytes, StateDigest: catalogTerminalDigest(c), Expires: result.Created + int64(catalogMaxAge/time.Second), Marked: now.UTC().Unix()}
}
func readCatalogRetirement(path string, request catalogRequestRecord, result catalogResultRecord) (catalogRetirementRecord, error) {
	raw, err := readRestoreBundle(path, "restic-catalog-retired-v1", "retired.json")
	if err != nil {
		return catalogRetirementRecord{}, ErrUncertain
	}
	return decodeCatalogRetirement(raw, request, result)
}
func decodeCatalogRetirement(raw []byte, request catalogRequestRecord, result catalogResultRecord) (catalogRetirementRecord, error) {
	var r catalogRetirementRecord
	if !validCatalogRequest(request) || result.RequestDigest != objectDigest(request) || result.Created <= 0 || result.Created > 253402300799 || !result.Quiescent || decodeRestoreRecord(raw, &r, 9) != nil || result.Status != "committed" && result.Status != "absent" || r.Format != 1 || r.Actor != "local-admin" || r.RequestDigest != objectDigest(request) || r.ResultDigest != objectDigest(result) || !digestID(r.StateDigest) || !digestID(r.PayloadDigest) || r.PayloadBytes < 1 || r.PayloadBytes > maxRestoreMetadata || result.Status == "committed" && (r.PayloadDigest != result.PayloadDigest || r.PayloadBytes != result.PayloadBytes) || r.Expires != result.Created+int64(catalogMaxAge/time.Second) || r.Marked < r.Expires || r.Marked > 253402300799 {
		return r, ErrUncertain
	}
	return r, nil
}

// checkRetiredCatalogPayload permits only exact expected survivors of unlink.
// A missing file is legitimate only after the complete retirement decision.
func checkRetiredCatalogPayload(journal string, r catalogRetirementRecord) error {
	path := filepath.Join(journal, "payload")
	if _, err := os.Lstat(path); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return ErrUncertain
	}
	entries, err := boundedEntries(path, 2)
	if err != nil {
		return ErrUncertain
	}
	for _, entry := range entries {
		if entry.Name() != "catalog.json" && entry.Name() != ".complete" || entry.IsDir() {
			return ErrUncertain
		}
		limit := maxRestoreMetadata
		if entry.Name() == ".complete" {
			limit = 65
		}
		file, err := privatefs.OpenPrivate(filepath.Join(path, entry.Name()), limit)
		if err != nil {
			return ErrUncertain
		}
		if entry.Name() == "catalog.json" {
			hash := sha256.New()
			size, copyErr := io.Copy(hash, io.LimitReader(file, int64(limit)+1))
			closeErr := file.Close()
			if copyErr != nil || closeErr != nil || size != int64(r.PayloadBytes) || hex.EncodeToString(hash.Sum(nil)) != r.PayloadDigest {
				return ErrUncertain
			}
		} else {
			raw, readErr := io.ReadAll(io.LimitReader(file, 66))
			closeErr := file.Close()
			if readErr != nil || closeErr != nil || string(raw) != "restic-catalog-payload-v1\n" {
				return ErrUncertain
			}
		}
	}
	return nil
}
func removeCatalogFiles(path string, names []string, limit int) error {
	if privateDirectory(path) != nil {
		return ErrUncertain
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return ErrUncertain
	}
	defer root.Close()
	for _, name := range names {
		info, err := root.Lstat(name)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || !info.Mode().IsRegular() || !privatefs.PrivateOwned(info) || info.Size() > int64(limit) {
			return ErrUncertain
		}
		// Recheck identity through the held root immediately before exact unlink.
		actual, err := root.Lstat(name)
		if err != nil || !os.SameFile(info, actual) {
			return ErrUncertain
		}
		if err := root.Remove(name); err != nil {
			return ErrUncertain
		}
		if privatefs.SyncDirectory(path) != nil {
			return ErrUncertain
		}
	}
	return nil
}
func purgeRetiredCatalogPayload(journal string, retired catalogRetirementRecord) error {
	if err := checkRetiredCatalogPayload(journal, retired); err != nil {
		return err
	}
	path := filepath.Join(journal, "payload")
	if _, err := os.Lstat(path); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return ErrUncertain
	}
	if err := removeCatalogFiles(path, []string{"catalog.json", ".complete"}, maxRestoreMetadata); err != nil {
		return err
	}
	root, err := os.OpenRoot(journal)
	if err != nil {
		return ErrUncertain
	}
	defer root.Close()
	if err := root.Remove("payload"); err != nil {
		return ErrUncertain
	}
	if privatefs.SyncDirectory(journal) != nil {
		return ErrUncertain
	}
	return nil
}
func discardPartialCatalogRetirement(journal string) error {
	path := filepath.Join(journal, "retiring")
	entries, err := boundedEntries(path, 1)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Name() != "retired.json" || entry.IsDir() {
			return ErrUncertain
		}
	}
	if err := removeCatalogFiles(path, []string{"retired.json"}, 4096); err != nil {
		return err
	}
	root, err := os.OpenRoot(journal)
	if err != nil {
		return ErrUncertain
	}
	defer root.Close()
	if root.Remove("retiring") != nil || privatefs.SyncDirectory(journal) != nil {
		return ErrUncertain
	}
	return nil
}
func promoteCatalogRetirement(journal string) error {
	root, err := os.OpenRoot(journal)
	if err != nil {
		return ErrUncertain
	}
	defer root.Close()
	if _, err := root.Lstat("retired"); !os.IsNotExist(err) {
		return ErrUncertain
	}
	if root.Rename("retiring", "retired") != nil || privatefs.SyncDirectory(journal) != nil {
		return ErrUncertain
	}
	return nil
}

// SweepExpiredCatalogs is a trusted internal clock-owner operation. Network
// timestamps must never be passed here. It touches only final private caches.
func (a *Adapter) SweepExpiredCatalogs(ctx context.Context, now time.Time) error {
	if now.IsZero() || now.Unix() <= 0 || now.Year() < 1 || now.Year() > 9999 {
		return ErrProtocol
	}
	ctx, leave, err := a.enter(ctx)
	if err != nil {
		return err
	}
	defer leave()
	a.mu.Lock()
	ready := a.recovered && !a.closed && len(a.uncertain) == 0
	a.mu.Unlock()
	if !ready || !a.catalogProfile() {
		return ErrUnavailable
	}
	known, err := a.config.Store.Inventory(ctx)
	if err != nil {
		return err
	}
	inventory := map[string]state.Claim{}
	for _, c := range known {
		inventory[c.ID] = c
	}
	a.catalogMu.Lock()
	defer a.catalogMu.Unlock()
	if err := a.sweepCatalogsLocked(ctx, inventory, now, true); err != nil {
		return a.catalogUncertain("catalog-maintenance")
	}
	return nil
}
func (a *Adapter) sweepCatalogsLocked(ctx context.Context, known map[string]state.Claim, now time.Time, create bool) error {
	entries, err := boundedEntries(filepath.Join(a.config.RuntimeDirectory, "catalogs"), maxOperations)
	if err != nil {
		return err
	}
	active := map[string]bool{}
	for _, c := range known {
		if c.Kind == state.CatalogJob && (c.State == "running" || c.State == "reconciling") {
			active[c.ExecutionID] = true
		}
	}
	for _, entry := range entries {
		if ctx.Err() != nil {
			return ErrUnavailable
		}
		if !entry.IsDir() || !randomID(entry.Name()) {
			return ErrUncertain
		}
		if active[entry.Name()] {
			continue
		}
		journal := catalogPath(a.config.RuntimeDirectory, entry.Name())
		_, payloadErr := os.Lstat(filepath.Join(journal, "payload"))
		_, stageErr := os.Lstat(filepath.Join(journal, "retiring"))
		if os.IsNotExist(payloadErr) && os.IsNotExist(stageErr) {
			continue
		}
		core, members, err := readCatalogCore(ctx, journal)
		if err != nil {
			return err
		}
		c, ok := known[core.request.Request.JobID]
		if !ok || c.Kind != state.CatalogJob || core.request.Request.ExecutionID != entry.Name() {
			return ErrUncertain
		}
		if c.State != "succeeded" && c.State != "failed" {
			if members["retiring"] || members["retired"] {
				return ErrUncertain
			}
			continue
		}
		if !catalogRetirementAuthority(c, core) {
			return ErrUncertain
		}
		if !members["retired"] && !members["retiring"] && (!create || now.Unix() < core.result.Created+int64(catalogMaxAge/time.Second)) {
			continue
		}
		intent, destination, err := a.catalogDestination(ctx, c)
		if err != nil {
			return err
		}
		b := a.bindings[c.PolicyID]
		historical := c
		historical.ExecutionID = core.request.Request.ExecutionID
		historical.Attempt = core.request.Request.Attempt
		if core.request != a.makeCatalogRequest(b, historical, intent) || destination.Check() != nil || !a.catalogPointBoundMode(ctx, b, intent, *core.result, false) {
			return ErrUncertain
		}
		if members["retired"] {
			retired, err := readCatalogRetirement(filepath.Join(journal, "retired"), core.request, *core.result)
			if err != nil || retired.StateDigest != catalogTerminalDigest(c) {
				return ErrUncertain
			}
			if err := purgeRetiredCatalogPayload(journal, retired); err != nil {
				return err
			}
			continue
		}
		if members["retiring"] {
			if _, err := readCatalogPayload(ctx, journal, core.result); err != nil {
				return err
			}
			if _, err := os.Lstat(filepath.Join(journal, "retiring", ".complete")); os.IsNotExist(err) {
				if err := discardPartialCatalogRetirement(journal); err != nil {
					return err
				}
			} else {
				retired, err := readCatalogRetirement(filepath.Join(journal, "retiring"), core.request, *core.result)
				if err != nil || retired.StateDigest != catalogTerminalDigest(c) {
					return ErrUncertain
				}
				if err := promoteCatalogRetirement(journal); err != nil {
					return err
				}
				if err := purgeRetiredCatalogPayload(journal, retired); err != nil {
					return err
				}
				continue
			}
		}
		if !create || now.Unix() < core.result.Created+int64(catalogMaxAge/time.Second) {
			continue
		}
		if _, err := readCatalogPayload(ctx, journal, core.result); err != nil {
			return err
		}
		raw, err := privatefs.ReadPrivate(filepath.Join(journal, "payload", "catalog.json"), maxRestoreMetadata)
		if err != nil {
			return err
		}
		retired := makeCatalogRetirement(core.request, *core.result, c, catalogBytesDigest(raw), len(raw), now)
		if err := writeRestoreBundle(filepath.Join(journal, "retiring"), "restic-catalog-retired-v1", "retired.json", retired); err != nil {
			return err
		}
		if err := promoteCatalogRetirement(journal); err != nil {
			return err
		}
		if err := purgeRetiredCatalogPayload(journal, retired); err != nil {
			return err
		}
	}
	return nil
}
