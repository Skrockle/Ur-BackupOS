package restic

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"time"

	"ur-backupos/internal/identifiers"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/state"
)

const maxCatalogPayloads = 32
const maxCatalogRuntimeBytes = 256 << 20
const catalogMaxAge = 24 * time.Hour

type catalogRequestRecord struct {
	Request       requestRecord `json:"request"`
	IntentDigest  string        `json:"intent_digest"`
	RuntimeDigest string        `json:"runtime_digest"`
}
type catalogResultRecord struct {
	Format         int       `json:"format"`
	RequestDigest  string    `json:"request_digest"`
	Status         string    `json:"status"`
	SnapshotID     string    `json:"snapshot_id"`
	SnapshotDigest string    `json:"snapshot_digest"`
	SnapshotTime   time.Time `json:"snapshot_time"`
	PayloadDigest  string    `json:"payload_digest"`
	PayloadBytes   int       `json:"payload_bytes"`
	Created        int64     `json:"created"`
	Quiescent      bool      `json:"quiescent"`
}
type catalogEvidence struct {
	request catalogRequestRecord
	result  *catalogResultRecord
	payload *directoryDisplay
	retired *catalogRetirementRecord
}

func catalogBytesDigest(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
func catalogPath(runtime, execution string) string {
	return filepath.Join(runtime, "catalogs", execution)
}
func (a *Adapter) makeCatalogRequest(b Binding, c state.Claim, intent state.CatalogRequest) catalogRequestRecord {
	runtime := struct {
		Manifest  runtimeManifest
		Directory string
	}{a.manifest, a.config.RuntimeDirectory}
	return catalogRequestRecord{Request: makeRequest(a.manifest.Instance, b, c), IntentDigest: objectDigest(intent), RuntimeDigest: objectDigest(runtime)}
}
func validCatalogRequest(r catalogRequestRecord) bool {
	return digestID(r.RuntimeDigest) && digestID(r.IntentDigest) && identifiers.Valid(r.Request.JobID) && identifiers.Valid(r.Request.PolicyID) && r.Request.Format == 1 && randomID(r.Request.Instance) && randomID(r.Request.ExecutionID) && r.Request.Attempt >= 1 && r.Request.Attempt <= 3 && digestID(r.Request.BindingDigest)
}
func decodeCatalogRequest(raw []byte) (catalogRequestRecord, error) {
	var r catalogRequestRecord
	if decodeRestoreRecord(raw, &r, 3) != nil || !validCatalogRequest(r) {
		return r, ErrUncertain
	}
	return r, nil
}
func decodeCatalogResult(raw []byte, request catalogRequestRecord) (catalogResultRecord, error) {
	var r catalogResultRecord
	if !validCatalogRequest(request) || decodeRestoreRecord(raw, &r, 10) != nil || r.Format != 1 || r.RequestDigest != objectDigest(request) || !r.Quiescent || r.Created <= 0 || r.Created > 253402300799 {
		return r, ErrUncertain
	}
	switch r.Status {
	case "committed":
		_, offset := r.SnapshotTime.Zone()
		if r.SnapshotTime.IsZero() || r.SnapshotTime.Year() < 1 || r.SnapshotTime.Year() > 9999 || offset != 0 {
			return r, ErrUncertain
		}
		if !digestID(r.SnapshotID) || !digestID(r.SnapshotDigest) || !digestID(r.PayloadDigest) || r.PayloadBytes < 1 || r.PayloadBytes > maxRestoreMetadata {
			return r, ErrUncertain
		}
	case "absent", "deferred":
		if !r.SnapshotTime.IsZero() || r.SnapshotID != "" || r.SnapshotDigest != "" || r.PayloadDigest != "" || r.PayloadBytes != 0 {
			return r, ErrUncertain
		}
	default:
		return r, ErrUncertain
	}
	return r, nil
}
func readCatalogCore(ctx context.Context, path string) (catalogEvidence, map[string]bool, error) {
	var p catalogEvidence
	if ctx.Err() != nil {
		return p, nil, ErrUnavailable
	}
	entries, err := boundedEntries(path, 5)
	if err != nil {
		return p, nil, ErrUncertain
	}
	members := map[string]bool{}
	for _, e := range entries {
		if !e.IsDir() || e.Name() != "request" && e.Name() != "result" && e.Name() != "payload" && e.Name() != "retired" && e.Name() != "retiring" {
			return p, nil, ErrUncertain
		}
		members[e.Name()] = true
	}
	if !members["request"] || members["retired"] && members["retiring"] {
		return p, nil, ErrUncertain
	}
	raw, err := readRestoreBundle(filepath.Join(path, "request"), "restic-catalog-request-v1", "request.json")
	if err != nil {
		return p, nil, ErrUncertain
	}
	p.request, err = decodeCatalogRequest(raw)
	if err != nil {
		return p, nil, err
	}
	if members["result"] {
		raw, err = readRestoreBundle(filepath.Join(path, "result"), "restic-catalog-result-v1", "result.json")
		if err != nil {
			return p, nil, ErrUncertain
		}
		result, err := decodeCatalogResult(raw, p.request)
		if err != nil {
			return p, nil, err
		}
		p.result = &result
	}
	return p, members, nil
}
func readCatalogPayload(ctx context.Context, path string, result *catalogResultRecord) (*directoryDisplay, error) {
	files, err := privatefs.ReadBoundedBundle(filepath.Join(path, "payload"), "restic-catalog-payload-v1", []string{"catalog.json"}, maxRestoreMetadata)
	if err != nil {
		return nil, ErrUncertain
	}
	items, err := boundedEntries(filepath.Join(path, "payload"), 2)
	if err != nil || len(items) != 2 {
		return nil, ErrUncertain
	}
	for _, item := range items {
		if item.Name() != "catalog.json" && item.Name() != ".complete" {
			return nil, ErrUncertain
		}
	}
	for _, name := range []string{"catalog.json", ".complete"} {
		f, err := privatefs.OpenPrivate(filepath.Join(path, "payload", name), maxRestoreMetadata)
		if err != nil {
			return nil, ErrUncertain
		}
		syncErr := f.Sync()
		closeErr := f.Close()
		if syncErr != nil || closeErr != nil {
			return nil, ErrUncertain
		}
	}
	if privatefs.SyncDirectory(filepath.Join(path, "payload")) != nil || privatefs.SyncDirectory(path) != nil {
		return nil, ErrUncertain
	}
	display, err := decodeDirectoryDisplay(ctx, files["catalog.json"])
	if err != nil {
		return nil, ErrUncertain
	}
	if result != nil && (result.Status != "committed" && result.Status != "absent" || result.Status == "committed" && (result.PayloadBytes != len(files["catalog.json"]) || result.PayloadDigest != catalogBytesDigest(files["catalog.json"]))) {
		return nil, ErrUncertain
	}
	return display, nil
}
func readCatalogJournal(ctx context.Context, path string) (catalogEvidence, error) {
	p, members, err := readCatalogCore(ctx, path)
	if err != nil {
		return p, err
	}
	if members["retiring"] {
		return p, ErrUncertain
	}
	if members["retired"] {
		if p.result == nil || p.result.Status != "committed" && p.result.Status != "absent" {
			return p, ErrUncertain
		}
		retired, err := readCatalogRetirement(filepath.Join(path, "retired"), p.request, *p.result)
		if err != nil {
			return p, err
		}
		if err := checkRetiredCatalogPayload(path, retired); err != nil {
			return p, err
		}
		p.retired = &retired
		return p, nil
	}
	if members["payload"] {
		p.payload, err = readCatalogPayload(ctx, path, p.result)
		if err != nil {
			return p, err
		}
	} else if p.result != nil && p.result.Status != "absent" && p.result.Status != "deferred" {
		return p, ErrUncertain
	}
	return p, nil
}
func (a *Adapter) catalogQuota(add int) error {
	entries, err := boundedEntries(filepath.Join(a.config.RuntimeDirectory, "catalogs"), maxOperations)
	if err != nil || add < 0 || add > maxRestoreMetadata {
		return ErrUncertain
	}
	count, total := 0, 0
	for _, entry := range entries {
		if !entry.IsDir() || !randomID(entry.Name()) {
			return ErrUncertain
		}
		if privateDirectory(catalogPath(a.config.RuntimeDirectory, entry.Name())) != nil {
			return ErrUncertain
		}
		payloadPath := filepath.Join(catalogPath(a.config.RuntimeDirectory, entry.Name()), "payload")
		if _, err := os.Lstat(payloadPath); os.IsNotExist(err) {
			continue
		} else if err != nil {
			return ErrUncertain
		}
		if privateDirectory(payloadPath) != nil {
			return ErrUncertain
		}
		file, err := privatefs.OpenPrivate(filepath.Join(catalogPath(a.config.RuntimeDirectory, entry.Name()), "payload", "catalog.json"), maxRestoreMetadata)
		if err != nil {
			return ErrUncertain
		}
		info, err := file.Stat()
		file.Close()
		if err != nil || info.Size() > int64(maxCatalogRuntimeBytes-total) {
			return ErrUncertain
		}
		count++
		total += int(info.Size())
	}
	if count > maxCatalogPayloads || add > 0 && count == maxCatalogPayloads || add > maxCatalogRuntimeBytes-total {
		return ErrUnavailable
	}
	return nil
}
