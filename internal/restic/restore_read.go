package restic

import (
	"context"
	"path/filepath"
	"time"

	"ur-backupos/internal/state"
)

// RestoreReceipt reports the historical independently checked completion. It
// does not attest to current target contents or authorize another operation.
type RestoreReceipt struct {
	SourceTime         time.Time `json:"source_time"`
	CheckedAt          time.Time `json:"checked_at"`
	Entries            int       `json:"entries"`
	Files              int       `json:"files"`
	Bytes              uint64    `json:"bytes"`
	VerificationMillis int64     `json:"verification_millis"`
	RestoreMillis      *int64    `json:"restore_millis,omitempty"`
	// ServiceOwner: the restored files belong to the service user.
	ServiceOwner  bool `json:"service_owner,omitempty"`
	OwnersChanged int  `json:"owners_changed,omitempty"`
	ModesCleared  int  `json:"modes_cleared,omitempty"`
}
type RestoreView struct {
	ID            string          `json:"id"`
	PointJobID    string          `json:"point_job_id"`
	DestinationID string          `json:"destination_id"`
	Status        string          `json:"status"`
	Requested     time.Time       `json:"requested"`
	Receipt       *RestoreReceipt `json:"receipt,omitempty"`
}

func projectRestoreReceipt(p restoreEvidence) *RestoreReceipt {
	if p.completion == nil {
		return nil
	}
	receipt := &RestoreReceipt{SourceTime: p.completion.SourceTime.UTC(), CheckedAt: p.verification.CheckedAt.UTC(), Entries: p.check.Entries, Files: p.check.Files, Bytes: p.check.Bytes, VerificationMillis: p.verification.VerificationMillis, ServiceOwner: p.completion.ServiceOwner, OwnersChanged: p.completion.OwnersChanged, ModesCleared: p.completion.ModesCleared}
	if p.completion.Format == 2 {
		millis := p.completion.RestoreMillis
		receipt.RestoreMillis = &millis
	}
	return receipt
}
func restoreReadState(c state.Claim) string {
	// Lease/token values are not receipt facts. Bind all terminal identity facts
	// again after reading, without exposing any of them through the DTO.
	return objectDigest(struct {
		ID, PolicyID, Kind, State, ExecutionID, Reference string
		Attempt                                           int
	}{c.ID, c.PolicyID, c.Kind, c.State, c.ExecutionID, c.Reference, c.Attempt})
}

// RestoreResult reads only the existing immutable completion owner. It never
// invokes the native engine, issues secrets, claims work or touches target data.
func (a *Adapter) RestoreResult(ctx context.Context, caller state.VaultCaller, id string) (RestoreView, error) {
	empty := RestoreView{}
	ctx, leave, err := a.enter(ctx)
	if err != nil {
		return empty, err
	}
	defer leave()
	a.mu.Lock()
	ready := a.recovered && !a.closed && len(a.uncertain) == 0
	a.mu.Unlock()
	if !ready || !a.config.RestoreTargets || !a.manifest.RestoreTargets || a.source == nil {
		return empty, ErrUnavailable
	}
	authorized, err := a.config.Store.RestoreRequest(ctx, caller, id)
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
	if current.Kind != "restore" {
		return empty, ErrUnavailable
	}
	intent, destination, err := a.restoreDestination(ctx, current)
	if err != nil || objectDigest(intent) != objectDigest(authorized) {
		return empty, ErrUnavailable
	}
	if _, err := a.restorePointJob(ctx, a.bindings[current.PolicyID], intent); err != nil {
		return empty, ErrUncertain
	}
	view := RestoreView{ID: id, PointJobID: intent.PointJobID, DestinationID: intent.DestinationID, Status: current.State, Requested: intent.Created}
	if current.State == "succeeded" {
		if !digestID(current.Reference) {
			return empty, ErrUncertain
		}
		a.mu.Lock()
		proof, known := a.completedRestores[current.ExecutionID]
		a.mu.Unlock()
		view.Status = "unavailable"
		if known {
			done := proof.completion
			if done == nil || proof.claim.ID != current.ID || proof.claim.PolicyID != current.PolicyID || proof.claim.Kind != "restore" || proof.claim.ExecutionID != current.ExecutionID || proof.claim.Attempt != current.Attempt || proof.start.Instance != a.manifest.Instance || proof.start.IntentDigest != objectDigest(intent) || proof.start.DestinationDigest != destination.Fingerprint() || proof.destination.Fingerprint() != destination.Fingerprint() || done.SnapshotID != intent.PointReference || objectDigest(*done) != current.Reference || !proof.unchanged(filepath.Join(a.config.RuntimeDirectory, "restore-target-"+current.ExecutionID)) {
				return empty, ErrUncertain
			}
			view.Status = "available"
			view.Receipt = projectRestoreReceipt(proof)
		}
	} else if current.State != "queued" && current.State != "running" && current.State != "reconciling" && current.State != "failed" {
		return empty, ErrUncertain
	}
	fresh, err := a.config.Store.RestoreRequest(ctx, caller, id)
	if err != nil || objectDigest(fresh) != objectDigest(intent) || destination.Check() != nil {
		return empty, ErrUnavailable
	}
	after, err := a.config.Store.Inventory(ctx)
	if err != nil {
		return empty, ErrUnavailable
	}
	for _, c := range after {
		if c.ID == id && restoreReadState(c) == restoreReadState(current) {
			return view, nil
		}
	}
	return empty, ErrUnavailable
}
