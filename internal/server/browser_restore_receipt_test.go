package server

import (
	"context"
	"errors"
	"testing"

	native "ur-backupos/internal/restic"
	"ur-backupos/internal/state"
)

type receiptAdapter struct {
	modelJobOwner
	id      string
	receipt native.RestoreReceipt
}

func (a *receiptAdapter) RestoreResult(_ context.Context, _ state.VaultCaller, id string) (native.RestoreView, error) {
	if id != a.id {
		return native.RestoreView{}, errors.New("not of this plan")
	}
	return native.RestoreView{ID: id, Receipt: &a.receipt}, nil
}

func TestRestoreDetailNamesTheOwnerDeviation(t *testing.T) {
	a := &receiptAdapter{modelJobOwner: modelJobOwner{done: make(chan struct{})}, id: "a"}
	c := &receiptAdapter{modelJobOwner: modelJobOwner{done: make(chan struct{})}, id: "c", receipt: native.RestoreReceipt{ServiceOwner: true, OwnersChanged: 207, ModesCleared: 2}}
	b := &browserUI{jobs: &localJobService{adapter: newRoutedJobAdapter(a, a, c)}}
	defer b.jobs.adapter.Close()
	facts := func(language, id string) []browserFact {
		return b.restoredOwnerFacts(context.Background(), state.LocalVaultCaller(), browserView{Language: language}, id)
	}
	if got := facts("en", "c"); len(got) != 2 || got[0].Value != "Service user of the appliance · 207 different from the backup" || got[1].Value != "2" {
		t.Fatal(got)
	}
	if got := facts("de", "a"); got != nil {
		t.Fatal("unchanged restore shows a deviation", got)
	}
	if got := facts("de", "unknown"); got != nil {
		t.Fatal(got)
	}
	b.jobs = nil
	if got := facts("de", "c"); got != nil {
		t.Fatal(got)
	}
}
