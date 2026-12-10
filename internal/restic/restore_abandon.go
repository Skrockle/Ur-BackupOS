package restic

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/restorebinding"
)

// Abandoned restore material is set aside, never deleted: the journal moves
// into <runtime>/abandoned/<execution>/journal, the managed box is renamed to
// abandoned-<execution> under the same private destination parent. Neither
// name carries a restore- prefix, so the recovery inventory no longer treats
// them as live or orphaned executions. Removing them is a separate, manual
// operator decision.
const abandonedDirectory = "abandoned"

var ErrAbandonFiles = errors.New("restore abandon file step refused")

// AbandonRecord is the evidence written next to the set-aside journal.
type AbandonRecord struct {
	Format        int    `json:"format"`
	JobID         string `json:"job_id,omitempty"`
	ExecutionID   string `json:"execution_id"`
	PolicyID      string `json:"policy_id,omitempty"`
	DestinationID string `json:"destination_id"`
	Reason        string `json:"reason"`
	Orphan        bool   `json:"orphan,omitempty"`
	Recorded      int64  `json:"recorded"`
	Journal       bool   `json:"journal"`
	Box           bool   `json:"box"`
}

func lookupDestination(c Config, destinationID, policyID string) (restorebinding.Binding, error) {
	for _, d := range c.RestoreDestinations {
		if d.ID() == destinationID && (policyID == "" || d.PolicyID() == policyID) {
			if d.Check() != nil {
				return restorebinding.Binding{}, ErrAbandonFiles
			}
			return d, nil
		}
	}
	return restorebinding.Binding{}, ErrAbandonFiles
}

// abandonLocksAbsent refuses while a native repository lock of the policy is
// published: a surviving restore worker could still write into the box.
func abandonLocksAbsent(c Config, policyID string) bool {
	for _, b := range c.Bindings {
		if b.PolicyID == policyID {
			return nativeLocksAbsent(b)
		}
	}
	return false
}

// AbandonRestoreFiles sets aside the journal and box of an execution that the
// state owner already closed with AbandonRestore. It is idempotent: material
// already set aside stays where it is. The server must be stopped (the caller
// holds the exclusive state lock).
func AbandonRestoreFiles(c Config, jobID, executionID, policyID, destinationID, reason string, now time.Time) (AbandonRecord, error) {
	record := AbandonRecord{Format: 1, JobID: jobID, ExecutionID: executionID, PolicyID: policyID, DestinationID: destinationID, Reason: reason, Recorded: now.UTC().Unix()}
	if !randomID(executionID) || privateDirectory(c.RuntimeDirectory) != nil || !abandonLocksAbsent(c, policyID) {
		return record, ErrAbandonFiles
	}
	destination, err := lookupDestination(c, destinationID, policyID)
	if err != nil {
		return record, err
	}
	return setAside(c, destination, record)
}

// AbandonOrphanBox sets aside a managed box restore-<execution> that no job
// run and no journal names any more, the case that blocks the startup
// inventory after manual state repair. The caller checks the state first.
func AbandonOrphanBox(c Config, executionID, reason string, now time.Time) (AbandonRecord, error) {
	record := AbandonRecord{Format: 1, ExecutionID: executionID, Reason: reason, Orphan: true, Recorded: now.UTC().Unix()}
	if !randomID(executionID) || privateDirectory(c.RuntimeDirectory) != nil {
		return record, ErrAbandonFiles
	}
	if _, err := os.Lstat(filepath.Join(c.RuntimeDirectory, "restore-target-"+executionID)); !os.IsNotExist(err) {
		return record, ErrAbandonFiles
	}
	var found []restorebinding.Binding
	seen := map[string]bool{}
	for _, d := range c.RestoreDestinations {
		if seen[d.ID()] {
			continue
		}
		seen[d.ID()] = true
		parent, err := d.OpenParent()
		if err != nil {
			return record, ErrAbandonFiles
		}
		_, statErr := parent.Lstat("restore-" + executionID)
		parent.Close()
		if statErr == nil {
			found = append(found, d)
		} else if !os.IsNotExist(statErr) {
			return record, ErrAbandonFiles
		}
	}
	if len(found) != 1 {
		return record, ErrAbandonFiles
	}
	if !abandonLocksAbsent(c, found[0].PolicyID()) {
		return record, ErrAbandonFiles
	}
	record.DestinationID = found[0].ID()
	record.PolicyID = found[0].PolicyID()
	return setAside(c, found[0], record)
}

func setAside(c Config, destination restorebinding.Binding, record AbandonRecord) (AbandonRecord, error) {
	execution := record.ExecutionID
	base := filepath.Join(c.RuntimeDirectory, abandonedDirectory)
	target := filepath.Join(base, execution)
	for _, dir := range []string{base, target} {
		if err := os.Mkdir(dir, 0o700); err != nil && !os.IsExist(err) {
			return record, ErrAbandonFiles
		}
		if privateDirectory(dir) != nil {
			return record, ErrAbandonFiles
		}
	}
	journal := filepath.Join(c.RuntimeDirectory, "restore-target-"+execution)
	moved := filepath.Join(target, "journal")
	switch _, err := os.Lstat(journal); {
	case err == nil:
		if _, err := os.Lstat(moved); !os.IsNotExist(err) {
			return record, ErrAbandonFiles
		}
		if os.Rename(journal, moved) != nil || privatefs.SyncDirectory(c.RuntimeDirectory) != nil || privatefs.SyncDirectory(target) != nil {
			return record, ErrAbandonFiles
		}
		record.Journal = true
	case os.IsNotExist(err):
		_, movedErr := os.Lstat(moved)
		record.Journal = movedErr == nil
	default:
		return record, ErrAbandonFiles
	}
	parent, err := destination.OpenParent()
	if err != nil {
		return record, ErrAbandonFiles
	}
	defer parent.Close()
	box, aside := "restore-"+execution, "abandoned-"+execution
	switch info, err := parent.Lstat(box); {
	case err == nil:
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return record, ErrAbandonFiles
		}
		if _, err := parent.Lstat(aside); !os.IsNotExist(err) {
			return record, ErrAbandonFiles
		}
		if parent.Rename(box, aside) != nil || syncRootDir(parent) != nil {
			return record, ErrAbandonFiles
		}
		record.Box = true
	case os.IsNotExist(err):
		_, asideErr := parent.Lstat(aside)
		record.Box = asideErr == nil
	default:
		return record, ErrAbandonFiles
	}
	evidence := filepath.Join(target, "abandon.json")
	if _, err := os.Lstat(evidence); os.IsNotExist(err) {
		raw, err := json.Marshal(record)
		if err != nil {
			return record, ErrAbandonFiles
		}
		file, err := os.OpenFile(evidence, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return record, ErrAbandonFiles
		}
		_, werr := file.Write(append(raw, '\n'))
		serr := file.Sync()
		cerr := file.Close()
		if werr != nil || serr != nil || cerr != nil || privatefs.SyncDirectory(target) != nil {
			return record, ErrAbandonFiles
		}
	} else if err != nil {
		return record, ErrAbandonFiles
	}
	return record, nil
}

func syncRootDir(root *os.Root) error {
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
