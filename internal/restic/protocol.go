// Package restic owns the bounded native restic protocol. A native snapshot
// alone is never a complete backup receipt. No engine is globally registered.
package restic

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"time"
	"ur-backupos/internal/identifiers"
	"ur-backupos/internal/nativeexec"
	"ur-backupos/internal/strictjson"
)

var ErrProtocol = errors.New("native restic output rejected")
var ErrEngine = errors.New("native restic operation failed")
var ErrIdentity = errors.New("native repository identity rejected")
var ErrUnavailable = errors.New("native execution unavailable")
var ErrStartWindow = errors.New("native start window closed")

const Version = nativeexec.ResticVersion
const LinuxAMD64Digest = nativeexec.ResticLinuxAMD64Digest
const maxOutput = 4 << 20
const maxSnapshots = 4096

func digestID(s string) bool {
	if len(s) != 64 {
		return false
	}
	b, e := hex.DecodeString(s)
	return e == nil && len(b) == 32 && hex.EncodeToString(b) == s
}
func randomID(s string) bool {
	if len(s) != 32 {
		return false
	}
	b, e := hex.DecodeString(s)
	return e == nil && len(b) == 16 && hex.EncodeToString(b) == s
}

type Summary struct {
	MessageType     string    `json:"message_type"`
	SnapshotID      string    `json:"snapshot_id"`
	DryRun          bool      `json:"dry_run"`
	FilesNew        uint64    `json:"files_new"`
	FilesChanged    uint64    `json:"files_changed"`
	FilesUnmodified uint64    `json:"files_unmodified"`
	DataBlobs       uint64    `json:"data_blobs"`
	TreeBlobs       uint64    `json:"tree_blobs"`
	DataAdded       uint64    `json:"data_added"`
	DataPacked      uint64    `json:"data_added_packed"`
	TotalFiles      uint64    `json:"total_files_processed"`
	TotalBytes      uint64    `json:"total_bytes_processed"`
	Duration        float64   `json:"total_duration"`
	BackupStart     time.Time `json:"backup_start"`
	BackupEnd       time.Time `json:"backup_end"`
}

func parseSummary(data []byte) (Summary, error) {
	var out Summary
	if len(data) > maxOutput {
		return out, ErrProtocol
	}
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 4096), 64<<10)
	found := false
	for scanner.Scan() {
		line := scanner.Bytes()
		if strictjson.ValidateFields(line) != nil {
			return Summary{}, ErrProtocol
		}
		var envelope struct {
			MessageType string `json:"message_type"`
		}
		if json.Unmarshal(line, &envelope) != nil {
			return Summary{}, ErrProtocol
		}
		if found {
			return Summary{}, ErrProtocol
		}
		switch envelope.MessageType {
		case "status", "verbose_status":
		case "summary":
			if json.Unmarshal(line, &out) != nil {
				return Summary{}, ErrProtocol
			}
			found = true
		default:
			return Summary{}, ErrProtocol
		}
	}
	if scanner.Err() != nil || !found || out.DryRun || !digestID(out.SnapshotID) || math.IsNaN(out.Duration) || math.IsInf(out.Duration, 0) || out.Duration < 0 || out.BackupStart.IsZero() || out.BackupEnd.Before(out.BackupStart) {
		return Summary{}, ErrProtocol
	}
	return out, nil
}

type Snapshot struct {
	ID             string   `json:"id"`
	Tree           string   `json:"tree"`
	Paths          []string `json:"paths"`
	Hostname       string   `json:"hostname"`
	Tags           []string `json:"tags"`
	ProgramVersion string   `json:"program_version"`
}

func parseSnapshots(data []byte) ([]Snapshot, error) {
	if len(data) > maxOutput || strictjson.ValidateFields(data) != nil {
		return nil, ErrProtocol
	}
	var out []Snapshot
	if json.Unmarshal(data, &out) != nil || len(out) > maxSnapshots || bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return nil, ErrProtocol
	}
	seen := map[string]bool{}
	for _, s := range out {
		if !digestID(s.ID) || !digestID(s.Tree) || seen[s.ID] || len(s.Paths) != 1 || len(s.Tags) != 4 || len(s.Hostname) > 64 || len(s.Paths[0]) > 4096 || s.ProgramVersion != "restic "+Version {
			return nil, ErrProtocol
		}
		seen[s.ID] = true
	}
	return out, nil
}
func executionTags(instance, policy, job, execution string) []string {
	return []string{"ubos-instance:" + instance, "ubos-policy:" + policy, "ubos-job:" + job, "ubos-execution:" + execution}
}
func executionFromTags(tags []string) (instance, policy, job, execution string, err error) {
	if len(tags) != 4 {
		return "", "", "", "", ErrProtocol
	}
	seen := map[string]bool{}
	for _, tag := range tags {
		key, value, ok := strings.Cut(tag, ":")
		if !ok || seen[key] {
			return "", "", "", "", ErrProtocol
		}
		seen[key] = true
		switch key {
		case "ubos-instance":
			instance = value
		case "ubos-policy":
			policy = value
		case "ubos-job":
			job = value
		case "ubos-execution":
			execution = value
		default:
			return "", "", "", "", ErrProtocol
		}
	}
	if !randomID(instance) || !randomID(execution) || !identifiers.Valid(policy) || !identifiers.Valid(job) {
		return "", "", "", "", ErrProtocol
	}
	return instance, policy, job, execution, nil
}
