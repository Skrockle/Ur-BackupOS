package restic

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"time"
	"ur-backupos/internal/identifiers"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/sourceexec"
	"ur-backupos/internal/strictjson"
)

type restoreStartRecord struct {
	Format            int    `json:"format"`
	Instance          string `json:"instance"`
	JobID             string `json:"job_id"`
	PolicyID          string `json:"policy_id"`
	ExecutionID       string `json:"execution_id"`
	Attempt           int    `json:"attempt"`
	IntentDigest      string `json:"intent_digest"`
	DestinationDigest string `json:"destination_digest"`
	TargetIdentity    string `json:"target_identity"`
	PlanDigest        string `json:"plan_digest"`
}
type restoreProcessRecord struct {
	Format      int    `json:"format"`
	StartDigest string `json:"start_digest"`
	Exit        int    `json:"exit"`
	Started     bool   `json:"started"`
	Quiescent   bool   `json:"quiescent"`
	Error       string `json:"error"`
}

func restorePlanDigest(p sourceexec.RestorePlan) string {
	p.Offer.LeaseUntil = time.Time{}
	return objectDigest(p)
}
func validRestoreStart(r restoreStartRecord) bool {
	return r.Format == 1 && randomID(r.Instance) && identifiers.Valid(r.JobID) && identifiers.Valid(r.PolicyID) && randomID(r.ExecutionID) && r.Attempt >= 1 && r.Attempt <= 3 && digestID(r.IntentDigest) && digestID(r.DestinationDigest) && digestID(r.TargetIdentity) && digestID(r.PlanDigest)
}
func decodeRestoreProcess(raw []byte, start restoreStartRecord) (restoreProcessRecord, error) {
	var r restoreProcessRecord
	if !validRestoreStart(start) || decodeRestoreRecord(raw, &r, 6) != nil || r.Format != 1 || r.StartDigest != objectDigest(start) {
		return r, ErrUncertain
	}
	switch r.Error {
	case "", "engine", "protocol", "identity", "unavailable", "start-window", "uncertain":
	default:
		return r, ErrUncertain
	}
	if r.Exit < -1 || r.Exit > 255 || !r.Started && (!r.Quiescent || r.Exit != -1) || r.Started && r.Quiescent && r.Exit < 0 || !r.Quiescent && r.Error != "uncertain" || r.Error == "" && (!r.Started || !r.Quiescent || r.Exit != 0) {
		return r, ErrUncertain
	}
	return r, nil
}
func decodeRestoreRecord(raw []byte, destination any, counts ...int) error {
	if len(raw) > 4096 || strictjson.Decode(raw, destination) != nil {
		return ErrUncertain
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return ErrUncertain
	}
	allowed := false
	for _, count := range counts {
		allowed = allowed || len(fields) == count
	}
	if !allowed {
		return ErrUncertain
	}
	for _, field := range fields {
		if bytes.Equal(bytes.TrimSpace(field), []byte("null")) {
			return ErrUncertain
		}
	}
	return nil
}
func writeRestoreBundle(path, kind, member string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil || len(raw) > 4096 {
		return ErrUncertain
	}
	if privatefs.CreateBundle(path, kind, map[string][]byte{member: raw}) != nil {
		return ErrUncertain
	}
	return nil
}
func readRestoreBundle(path, kind, member string) ([]byte, error) {
	entries, err := boundedEntries(path, 2)
	if err != nil || len(entries) != 2 {
		return nil, ErrUncertain
	}
	for _, entry := range entries {
		if entry.Name() != member && entry.Name() != ".complete" {
			return nil, ErrUncertain
		}
	}
	files, err := privatefs.ReadBoundedBundle(path, kind, []string{member}, 4096)
	if err != nil {
		return nil, ErrUncertain
	}
	for _, name := range []string{member, ".complete"} {
		f, err := privatefs.OpenPrivate(filepath.Join(path, name), 4096)
		if err != nil {
			return nil, ErrUncertain
		}
		syncErr := f.Sync()
		closeErr := f.Close()
		if syncErr != nil || closeErr != nil {
			return nil, ErrUncertain
		}
	}
	if privatefs.SyncDirectory(path) != nil || privatefs.SyncDirectory(filepath.Dir(path)) != nil {
		return nil, ErrUncertain
	}
	return files[member], nil
}
func readRestoreStart(path string, expected restoreStartRecord) error {
	raw, err := readRestoreBundle(path, "restic-restore-start-v1", "start.json")
	if err != nil {
		return err
	}
	var actual restoreStartRecord
	if strictjson.Decode(raw, &actual) != nil || !validRestoreStart(actual) || actual != expected {
		return ErrUncertain
	}
	return nil
}
func readRestoreProcess(path string, start restoreStartRecord) (restoreProcessRecord, error) {
	raw, err := readRestoreBundle(path, "restic-restore-process-v1", "process.json")
	if err != nil {
		return restoreProcessRecord{}, err
	}
	return decodeRestoreProcess(raw, start)
}
