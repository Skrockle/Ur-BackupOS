package restic

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/state"
	"ur-backupos/internal/strictjson"
)

// A runtime that is created anew beside an existing state, on a new system
// disk, has none of the journals the state refers to
// (docs/architecture/2026-12-27-plan-restore-rebuild.md).

const (
	rebuiltKind  = "restic-runtime-rebuilt-v1"
	rebuiltFile  = "rebuilt.json"
	rebuiltLimit = 1 << 20
)

type rebuiltRecord struct {
	Format     int                 `json:"format"`
	Recorded   int64               `json:"recorded"`
	Rejections []rebuiltLostReject `json:"rejections"`
}

type rebuiltLostReject struct {
	JobID       string `json:"job_id"`
	PolicyID    string `json:"policy_id"`
	ExecutionID string `json:"execution_id"`
	Digest      string `json:"digest"`
}

// InitializeRebuilt creates the runtime like Initialize and records which
// refused restores of its policies were already final in the state. Only for
// exactly those the inventory does without their journal. They stay refused;
// nothing in the record is a result of a restore.
func InitializeRebuilt(ctx context.Context, c Config, now time.Time) error {
	adapter, err := Initialize(ctx, c)
	if err != nil {
		return err
	}
	return errors.Join(writeRebuilt(ctx, c, now), adapter.Close())
}

func writeRebuilt(ctx context.Context, c Config, now time.Time) error {
	ledger, err := c.Store.RestoreRejectionInventory(ctx)
	if err != nil {
		return err
	}
	owned := map[string]bool{}
	for _, b := range c.Bindings {
		owned[b.PolicyID] = true
	}
	record := rebuiltRecord{Format: 1, Recorded: now.UTC().Unix(), Rejections: []rebuiltLostReject{}}
	for _, e := range ledger {
		if owned[e.PolicyID] {
			record.Rejections = append(record.Rejections, rebuiltLostReject{e.JobID, e.PolicyID, e.ExecutionID, e.Digest})
		}
	}
	data, err := json.Marshal(record)
	if err != nil {
		return err
	}
	return privatefs.CreateBoundedBundle(filepath.Join(c.RuntimeDirectory, "rebuilt"), rebuiltKind, map[string][]byte{rebuiltFile: data}, rebuiltLimit)
}

func (a *Adapter) lostRejections() (map[state.RejectionEvidence]bool, error) {
	path := filepath.Join(a.config.RuntimeDirectory, "rebuilt")
	if _, err := os.Lstat(path); os.IsNotExist(err) {
		return nil, nil
	}
	files, err := privatefs.ReadBoundedBundle(path, rebuiltKind, []string{rebuiltFile}, rebuiltLimit)
	var record rebuiltRecord
	if err != nil || strictjson.Decode(files[rebuiltFile], &record) != nil || record.Format != 1 || record.Recorded <= 0 {
		return nil, ErrUncertain
	}
	lost := map[state.RejectionEvidence]bool{}
	for _, r := range record.Rejections {
		lost[state.RejectionEvidence{JobID: r.JobID, PolicyID: r.PolicyID, ExecutionID: r.ExecutionID, Digest: r.Digest}] = true
	}
	return lost, nil
}
