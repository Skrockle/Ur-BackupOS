package server

import (
	"net/http"
	"time"
)

type browserStorageView struct {
	ObservedAt, Total, Free, HealAt, HealStatus string
	Online, Missing, Replacement                int
	Devices                                     []browserStorageDevice
}

type browserStorageDevice struct {
	Slot              int
	State, StateKey   string
	Replacement       bool
	Size, Free, Model string
}

func (b *browserUI) storagePage(w http.ResponseWriter, r *http.Request, v browserView, fail func(int, string)) {
	if !v.CanStorage {
		fail(http.StatusForbidden, "Speicher benötigt Administratorrechte.")
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		fail(http.StatusMethodNotAllowed, "Diese Methode ist nicht verfügbar.")
		return
	}
	if r.URL.RawQuery != "" {
		fail(http.StatusBadRequest, "Ungültiger Verwaltungsaufruf.")
		return
	}
	v.Title = "Speicher"
	v.Section = "storage"
	v.Storage = &browserStorageView{}
	v.Storage.HealStatus = v.Text("Nicht unabhängig geprüft")
	if b.storageObservationFile == "" {
		v.Notice = "Keine lokale Speicherbeobachtung konfiguriert."
		b.render(w, http.StatusOK, v)
		return
	}
	obs, err := readStorageObservation(b.storageObservationFile)
	if err != nil {
		v.Error = "Speicherbeobachtung nicht verfügbar. Seite erneut öffnen."
		b.render(w, http.StatusServiceUnavailable, v)
		return
	}
	now := time.Now()
	v.Storage.ObservedAt = v.Date(obs.ObservedAt)
	if now.Sub(obs.ObservedAt) > storageObservationLifetime {
		v.Notice = "Speicherbeobachtung ist veraltet."
	} else {
		if c := obs.Capacity; c != nil {
			v.Storage.Total = v.size(float64(*c.Total))
			v.Storage.Free = v.size(float64(*c.Free))
		}
		for _, device := range obs.Devices {
			d := browserStorageDevice{Slot: device.Slot, Replacement: *device.Replacement, StateKey: device.State, Model: device.Model}
			if device.SizeBytes != nil {
				d.Size = v.size(float64(*device.SizeBytes))
			}
			if device.FreeBytes != nil {
				d.Free = v.size(float64(*device.FreeBytes))
			}
			switch device.State {
			case "online":
				v.Storage.Online++
				d.State = v.Text("Online")
			case "missing":
				v.Storage.Missing++
				d.State = v.Text("Fehlend")
			default:
				d.State = v.Text("Unbekannt")
			}
			if d.Replacement {
				v.Storage.Replacement++
			}
			v.Storage.Devices = append(v.Storage.Devices, d)
		}
	}
	if heal := obs.Heal; heal != nil {
		v.Storage.HealAt = v.Date(heal.CheckedAt)
		switch {
		case now.Sub(heal.CheckedAt) > storageObservationLifetime:
			v.Storage.HealStatus = v.Text("Heal-Prüfung ist veraltet")
		case heal.Result == "verified":
			v.Storage.HealStatus = v.Text("Zum angegebenen Zeitpunkt unabhängig verifiziert")
		default:
			v.Storage.HealStatus = v.Text("Unabhängige Prüfung: Heal unvollständig")
		}
	}
	b.render(w, http.StatusOK, v)
}
