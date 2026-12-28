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
func (b *browserUI) poolCreate(r *http.Request, v *browserView, view *browserPoolView, devices []storageprov.Device, serials []string, posted bool) int {
	h := b.poolSpool
	if h == nil {
		return http.StatusOK
	}
	members, err := storageprov.PoolMembers(devices, h.mountRoot)
	if err != nil || len(members) != 0 {
		view.OldDisks = false
		return http.StatusOK
	}
	cv := &browserPoolCreateView{Phrase: poolCreatePhrase}
	if st, ok := h.readStatus(); ok {
		switch st.State {
		case "running":
			cv.Running, cv.State = true, v.Text("Läuft")
		case "done":
			cv.Done, cv.State = true, v.Text("Abgeschlossen")
		default:
			cv.Failed, cv.State, cv.Error = true, v.Text("Fehlgeschlagen"), st.Error
		}
	}
	if view.Digest != "" && view.Error == "" {
		cv.Digest, cv.Serials = view.Digest, serials
	}
	if cv.Digest == "" && cv.State == "" && !posted {
		return http.StatusOK
	}
	view.Create = cv
	if !posted {
		return http.StatusOK
	}
	targets := make([]storageprov.Target, 0, len(serials))
	for i, s := range serials {
		targets = append(targets, storageprov.Target{Slot: fmt.Sprintf("s%d", i), Serial: s})
	}
	switch {
	case cv.Running:
		v.Error = "Ein Auftrag läuft bereits."
		return http.StatusConflict
	case cv.Digest == "" || r.PostForm.Get("confirm") != poolCreatePhrase || r.PostForm.Get("digest") != cv.Digest:
		v.Error = "Die Bestätigung stimmt nicht oder die Datenträger haben sich geändert. Plan neu erstellen und erneut prüfen."
		return http.StatusConflict
	case h.writeCreate(cv.Digest, targets) != nil:
		v.Error = "Anfrage konnte nicht abgelegt werden."
		return http.StatusServiceUnavailable
	}
	v.Notice = "Auftrag übergeben. Der Status erscheint hier; Seite neu laden."
	return http.StatusOK
}
