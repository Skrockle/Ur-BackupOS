package server

import (
	"fmt"
	"net/http"

	"ur-backupos/internal/storageprov"
)

// poolCreate offers and hands over building the first pool. It needs the
// helper spool, no existing pool member and a plan of eight empty disks;
// disks with old LUKS data are never offered here. The POST plans again from
// the posted serials and must reproduce the shown digest. Rationale:
// docs/architecture/2026-12-20-pool-create-rustfs.md.
func (b *browserUI) poolCreate(r *http.Request, v *browserView, view *browserPoolView, serials []string) (status int, asked bool) {
	planned := view.Choose.Error == "" && view.Digest != ""
	if planned {
		view.Create = &browserPoolCreateView{Phrase: poolCreatePhrase, Digest: view.Digest, Serials: serials}
	}
	if r.URL.Path != "/admin/storage/pool/create" {
		return http.StatusOK, false
	}
	targets := make([]storageprov.Target, 0, len(serials))
	for i, s := range serials {
		targets = append(targets, storageprov.Target{Slot: fmt.Sprintf("s%d", i), Serial: s})
	}
	switch {
	case !planned || r.PostForm.Get("confirm") != poolCreatePhrase || r.PostForm.Get("digest") != view.Digest:
		v.Error = "Die Bestätigung stimmt nicht oder die Datenträger haben sich geändert. Plan neu erstellen und erneut prüfen."
		return http.StatusConflict, false
	case b.poolSpool.writeCreate(view.Digest, targets) != nil:
		v.Error = "Anfrage konnte nicht abgelegt werden."
		return http.StatusServiceUnavailable, false
	}
	return http.StatusOK, true
}
