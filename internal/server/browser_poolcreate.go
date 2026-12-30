package server

import (
	"net/http"

	"ur-backupos/internal/storageprov"
)

// poolCreate offers and hands over building the first pool. It needs the
// helper spool, no existing pool member and a plan of empty disks; disks with
// old LUKS data are never offered here. The POST plans again from the posted
// disks, group width and EC level and must reproduce the shown digest.
// Rationale: docs/architecture/2026-12-20-pool-create-rustfs.md.
func (b *browserUI) poolCreate(r *http.Request, v *browserView, view *browserPoolView) (status int, asked bool) {
	plan := view.Choose.Plan
	if plan != nil {
		view.Create = &browserPoolCreateView{Phrase: poolCreatePhrase, Digest: plan.Digest, Width: r.PostForm.Get("width"), Parity: plan.shape.Layout.Parity}
		for _, t := range plan.targets {
			view.Create.Serials = append(view.Create.Serials, t.Serial)
		}
		view.Create.Serials = append(view.Create.Serials, plan.shape.Reserve...)
	}
	if r.URL.Path != "/admin/storage/pool/create" {
		return http.StatusOK, false
	}
	switch {
	case plan == nil || r.PostForm.Get("confirm") != poolCreatePhrase || r.PostForm.Get("digest") != plan.Digest:
		v.Error = "Die Bestätigung stimmt nicht oder die Datenträger haben sich geändert. Plan neu erstellen und erneut prüfen."
		return http.StatusConflict, false
	case b.poolSpool.writeCreate(plan.Digest, plan.targets, plan.shape) != nil:
		v.Error = "Anfrage konnte nicht abgelegt werden."
		return http.StatusServiceUnavailable, false
	}
	return http.StatusOK, true
}

// poolShape is the shape of the pool that exists. known is false when the
// public slot list cannot be trusted; then nothing may be derived from it.
func (b *browserUI) poolShape() (shape storageprov.Shape, known bool) {
	list := ""
	if b.poolHealth != nil {
		list = b.poolHealth.slotList
	}
	shape, err := storageprov.PublishedShape(list)
	return shape, err == nil
}
