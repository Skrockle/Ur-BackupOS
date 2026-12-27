package server

import (
	"context"

	native "ur-backupos/internal/restic"
	"ur-backupos/internal/state"
)

type restoreResultReader interface {
	RestoreResult(context.Context, state.VaultCaller, string) (native.RestoreView, error)
}

// restoreReceipt asks the adapters for the receipt of a completed restore.
// Only the adapter of its own plan answers.
func (s *localJobService) restoreReceipt(ctx context.Context, caller state.VaultCaller, id string) *native.RestoreReceipt {
	if s == nil {
		return nil
	}
	adapters := []ownedJobAdapter{s.adapter}
	if routed, ok := s.adapter.(*routedJobAdapter); ok {
		adapters = routed.children
	}
	for _, adapter := range adapters {
		if reader, ok := adapter.(restoreResultReader); ok {
			if view, err := reader.RestoreResult(ctx, caller, id); err == nil && view.Receipt != nil {
				return view.Receipt
			}
		}
	}
	return nil
}

// restoredOwnerFacts names what differs from the backup by intention.
// A changed owner also becomes the notice of the page.
func (b *browserUI) restoredOwnerFacts(ctx context.Context, caller state.VaultCaller, v *browserView, id string) []browserFact {
	receipt := b.jobs.restoreReceipt(ctx, caller, id)
	if receipt == nil || !receipt.ServiceOwner {
		return nil
	}
	owner := v.Text("Dienstbenutzer der Appliance")
	if receipt.OwnersChanged > 0 {
		owner += " · " + v.Number(receipt.OwnersChanged) + " " + v.Text("abweichend von der Sicherung")
		v.Notice = "Die Dateien gehören nicht mehr den ursprünglichen Benutzern."
	}
	facts := []browserFact{{Label: "Eigentümer der Dateien", Value: owner}}
	if receipt.ModesCleared > 0 {
		facts = append(facts, browserFact{Label: "Entfernte Sonderrechte (setuid, setgid, sticky)", Value: v.Number(receipt.ModesCleared)})
	}
	return facts
}
