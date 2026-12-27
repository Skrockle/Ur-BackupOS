package restic

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"ur-backupos/internal/identifiers"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/state"
	"ur-backupos/internal/strictjson"
)

// maxOperations follows the number of jobs the state holds.
const maxOperations = 65536

var ErrUncertain = errors.New("native execution requires reconciliation")

type requestRecord struct {
	Format        int    `json:"format"`
	Instance      string `json:"instance"`
	JobID         string `json:"job_id"`
	PolicyID      string `json:"policy_id"`
	ExecutionID   string `json:"execution_id"`
	Attempt       int    `json:"attempt"`
	BindingDigest string `json:"binding_digest"`
}
type resultRecord struct {
	Format         int    `json:"format"`
	RequestDigest  string `json:"request_digest"`
	Status         string `json:"status"`
	Exit           int    `json:"exit"`
	Started        bool   `json:"started"`
	SnapshotID     string `json:"snapshot_id"`
	SnapshotDigest string `json:"snapshot_digest"`
}
type operation struct {
	Request requestRecord
	Result  *resultRecord
}

func objectDigest(value any) string {
	data, _ := json.Marshal(value)
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}
func makeRequest(instance string, b Binding, c state.Claim) requestRecord {
	return requestRecord{1, instance, c.ID, c.PolicyID, c.ExecutionID, c.Attempt, objectDigest(b)}
}
func boundedEntries(path string, max int) ([]os.DirEntry, error) {
	if privateDirectory(path) != nil {
		return nil, ErrUncertain
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, ErrUncertain
	}
	defer root.Close()
	dir, err := root.Open(".")
	if err != nil {
		return nil, ErrUncertain
	}
	defer dir.Close()
	entries, err := dir.ReadDir(max + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, ErrUncertain
	}
	if len(entries) > max {
		return nil, ErrUncertain
	}
	return entries, nil
}
func operationPath(root, execution string) string {
	return filepath.Join(root, "operations", execution)
}
func readOperation(root string, b Binding, instance, execution string) (*operation, error) {
	path := operationPath(root, execution)
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil || !info.IsDir() || !privatefs.PrivateOwned(info) {
		return nil, ErrUncertain
	}
	entries, err := boundedEntries(path, 3)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if entry.Name() != "request" && entry.Name() != "result" {
			return nil, ErrUncertain
		}
	}
	data, err := privatefs.ReadBundle(filepath.Join(path, "request"), "restic-request-v1", []string{"request.json"})
	if err != nil {
		return nil, ErrUncertain
	}
	var req requestRecord
	if strictjson.Decode(data["request.json"], &req) != nil || req.Format != 1 || !identifiers.Valid(req.JobID) || req.Instance != instance || req.PolicyID != b.PolicyID || req.ExecutionID != execution || !randomID(execution) || req.Attempt < 1 || req.Attempt > 3 || req.BindingDigest != objectDigest(b) {
		return nil, ErrUncertain
	}
	op := &operation{Request: req}
	resultPath := filepath.Join(path, "result")
	if _, err = os.Lstat(resultPath); os.IsNotExist(err) {
		return op, nil
	} else if err != nil {
		return nil, ErrUncertain
	}
	data, err = privatefs.ReadBundle(resultPath, "restic-result-v1", []string{"result.json"})
	if err != nil {
		return nil, ErrUncertain
	}
	var result resultRecord
	if strictjson.Decode(data["result.json"], &result) != nil || !validResult(req, result) {
		return nil, ErrUncertain
	}
	// Reconfirm durability after a previously interrupted/failed final flush.
	for _, name := range []string{"result.json", ".complete"} {
		f, e := privatefs.OpenPrivate(filepath.Join(resultPath, name), 64<<10)
		if e != nil {
			return nil, ErrUncertain
		}
		e = f.Sync()
		f.Close()
		if e != nil {
			return nil, ErrUncertain
		}
	}
	if privatefs.SyncDirectory(resultPath) != nil || privatefs.SyncDirectory(path) != nil {
		return nil, ErrUncertain
	}
	op.Result = &result
	return op, nil
}
func validResult(req requestRecord, result resultRecord) bool {
	if result.Format != 1 || result.RequestDigest != objectDigest(req) {
		return false
	}
	hasPoint := digestID(result.SnapshotID) && digestID(result.SnapshotDigest)
	if (result.SnapshotID != "" || result.SnapshotDigest != "") && !hasPoint {
		return false
	}
	switch result.Status {
	case "committed":
		return result.Started && result.Exit == 0 && hasPoint
	case "failed":
		return result.Started && result.Exit != 0 && result.Exit >= -1 && result.Exit <= 255
	case "deferred":
		return !result.Started && result.Exit == -1 && !hasPoint
	case "absent":
		return result.Exit == -1 && !hasPoint
	default:
		return false
	}
}
func prepareOperation(root string, b Binding, instance string, c state.Claim) (requestRecord, error) {
	req := makeRequest(instance, b, c)
	if op, err := readOperation(root, b, instance, c.ExecutionID); err != nil {
		return req, err
	} else if op != nil {
		return req, ErrUncertain
	}
	entries, err := boundedEntries(filepath.Join(root, "operations"), maxOperations)
	if err != nil || len(entries) >= maxOperations {
		return req, ErrUncertain
	}
	path := operationPath(root, c.ExecutionID)
	if err = os.Mkdir(path, 0o700); err != nil {
		return req, ErrUncertain
	}
	if privatefs.SyncDirectory(filepath.Dir(path)) != nil {
		return req, ErrUncertain
	}
	data, err := json.Marshal(req)
	if err != nil {
		return req, err
	}
	if err = privatefs.CreateBundle(filepath.Join(path, "request"), "restic-request-v1", map[string][]byte{"request.json": data}); err != nil {
		return req, ErrUncertain
	}
	return req, nil
}
func writeResult(root string, req requestRecord, result resultRecord) error {
	if !validResult(req, result) {
		return ErrUncertain
	}
	data, err := json.Marshal(result)
	if err != nil {
		return err
	}
	if err = privatefs.CreateBundle(filepath.Join(operationPath(root, req.ExecutionID), "result"), "restic-result-v1", map[string][]byte{"result.json": data}); err != nil {
		return ErrUncertain
	}
	return nil
}
func rawSnapshots(b Binding) (map[string]string, error) {
	if verifyConfig(b) != nil {
		return nil, ErrIdentity
	}
	entries, err := boundedEntries(filepath.Join(b.RepositoryPath, "snapshots"), maxSnapshots)
	if err != nil {
		return nil, err
	}
	points := map[string]string{}
	for _, entry := range entries {
		if !digestID(entry.Name()) || !entry.Type().IsRegular() {
			return nil, ErrUncertain
		}
		data, e := privatefs.ReadPrivate(filepath.Join(b.RepositoryPath, "snapshots", entry.Name()), 2<<20)
		if e != nil {
			return nil, ErrUncertain
		}
		h := sha256.Sum256(data)
		points[entry.Name()] = hex.EncodeToString(h[:])
	}
	return points, nil
}
func nativeLocksAbsent(b Binding) bool {
	if networkRepository(b) {
		// The REST server manages repository locks server-side and the S3
		// backend's locks are repository objects managed by the engine itself;
		// the local lock directory check does not apply to network bindings.
		return true
	}
	entries, err := boundedEntries(filepath.Join(b.RepositoryPath, "locks"), 128)
	return err == nil && len(entries) == 0
}
func sameRequest(a, b requestRecord) bool { return reflect.DeepEqual(a, b) }
