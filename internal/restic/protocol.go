// Package restic owns the bounded native restic protocol. A native snapshot
// alone is never a complete backup receipt. No engine is globally registered.
package restic

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"time"
	"ur-backupos/internal/backuptags"
	"ur-backupos/internal/nativeexec"
	"ur-backupos/internal/state"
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

// A backup leaves two snapshots, the data and its manifest. Ten years of daily
// backups are 7300 of them with less than 1 KiB each in the list.
const maxSnapshots = 16384
const maxSnapshotOutput = 24 << 20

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
	Time           time.Time `json:"time"`
	ID             string    `json:"id"`
	Tree           string    `json:"tree"`
	Paths          []string  `json:"paths"`
	Hostname       string    `json:"hostname"`
	Tags           []string  `json:"tags"`
	ProgramVersion string    `json:"program_version"`
	// Summary is read by stats only; its content never rejects a point.
	Summary json.RawMessage `json:"summary,omitempty"`
}

// stats reads what the engine measured for this point. Missing or implausible
// values give the unknown zero value, never an error: they are shown only.
func (s Snapshot) stats() state.BackupStats {
	var m struct {
		Start *time.Time `json:"backup_start"`
		End   *time.Time `json:"backup_end"`
		Total *int64     `json:"total_bytes_processed"`
		Added *int64     `json:"data_added_packed"`
		Files *int64     `json:"total_files_processed"`
	}
	if json.Unmarshal(s.Summary, &m) != nil || m.Start == nil || m.End == nil || m.Total == nil || m.Added == nil || m.Files == nil || m.End.Before(*m.Start) {
		return state.BackupStats{}
	}
	stats := state.BackupStats{StartedAt: m.Start.Unix(), EndedAt: m.End.Unix(), TotalBytes: *m.Total, AddedBytes: *m.Added, Files: *m.Files}
	if !stats.Known() {
		return state.BackupStats{}
	}
	return stats
}

// isManifest reports whether the point carries the exact attribution of a
// source launcher manifest snapshot (four execution tags plus the role tag).
// Such a point is expectation evidence only: it is never a data or restore
// point.
func (s Snapshot) isManifest() bool {
	_, _, _, _, err := backuptags.ParseManifest(s.Tags)
	return err == nil
}

func parseSnapshots(data []byte) ([]Snapshot, error) {
	if len(data) > maxSnapshotOutput || strictjson.ValidateFields(data) != nil {
		return nil, ErrProtocol
	}
	var out []Snapshot
	if json.Unmarshal(data, &out) != nil || len(out) > maxSnapshots || bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return nil, ErrProtocol
	}
	seen := map[string]bool{}
	for _, s := range out {
		if !digestID(s.ID) || !digestID(s.Tree) || seen[s.ID] || len(s.Paths) != 1 || (len(s.Tags) != 4 && !s.isManifest()) || len(s.Hostname) > 64 || len(s.Paths[0]) > 4096 || s.ProgramVersion != "restic "+Version {
			return nil, ErrProtocol
		}
		seen[s.ID] = true
	}
	return out, nil
}

// snapshotRawDigests maps each snapshot ID to the digest of its raw JSON
// entry in the pinned engine's snapshots output: the native metadata object
// identity for network repositories, where no local snapshot file exists.
func snapshotRawDigests(data []byte) (map[string]string, error) {
	if len(data) > maxSnapshotOutput {
		return nil, ErrProtocol
	}
	var raw []json.RawMessage
	if json.Unmarshal(data, &raw) != nil || bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return nil, ErrProtocol
	}
	if len(raw) > maxSnapshots {
		return nil, ErrProtocol
	}
	points, err := parseSnapshots(data)
	if err != nil {
		return nil, err
	}
	if len(raw) != len(points) {
		return nil, ErrProtocol
	}
	digests := map[string]string{}
	for i, point := range points {
		sum := sha256.Sum256(raw[i])
		digests[point.ID] = hex.EncodeToString(sum[:])
	}
	return digests, nil
}

func executionTags(instance, policy, job, execution string) []string {
	tags, _ := backuptags.New(instance, policy, job, execution)
	return tags
}
func executionFromTags(tags []string) (string, string, string, string, error) {
	i, p, j, e, err := backuptags.Parse(tags)
	if err != nil {
		return "", "", "", "", ErrProtocol
	}
	return i, p, j, e, nil
}
