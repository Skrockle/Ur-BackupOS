package server

import (
	"net/http"
	"time"
)

type browserStorageView struct {
	ObservedAt, Total, Free, HealAt, HealStatus string
	Online, Missing, Replacement                int
	Devices                                     []browserStorageDevice
	Pool                                        *browserStoragePool
}

// browserStoragePool is the engine level view. Every value the engine did not
// report stays empty and renders as unknown.
type browserStoragePool struct {
	Engine, Status, ReadQuorum, WriteQuorum, Missing, Unavailable string
	Buckets, Objects, DataSize, Usable                            string
	Sets                                                          []browserStorageSet
	Recovery                                                      *browserRecovery
}

// browserRecovery is the replacement recovery panel. Attention marks any
// state that needs an operator: a blocked, failed or unknown generation, or a
// drive online without an engine identity.
type browserRecovery struct {
	Summary      string
	Attention    bool
	Definitive   string
	Unidentified string
	Records      []browserRecoveryRecord
	Blocked      []browserRecoveryBlock
}

type browserRecoveryRecord struct{ State, Targets, Reason string }
type browserRecoveryBlock struct{ Reason, Since, Reserves string }

var recoveryStateLabels = map[string]string{
	"waiting_for_replacement": "Wartet auf Ersatz",
	"running":                 "Läuft",
	"incomplete":              "Unvollständig",
	"unrecoverable":           "Nicht wiederherstellbar",
	"cleanup_pending":         "Aufräumen ausstehend",
	"completed":               "Abgeschlossen",
	"unknown":                 "Unbekannt",
}

func recoveryView(v browserView, r *storageRecovery) *browserRecovery {
	out := &browserRecovery{Definitive: v.Text("Nein"), Unidentified: v.Text("Unbekannt")}
	if r.Definitive {
		out.Definitive = v.Text("Ja")
	}
	open := 0
	for _, rec := range r.Records {
		out.Records = append(out.Records, browserRecoveryRecord{State: v.Text(recoveryStateLabels[rec.State]), Targets: v.Number(rec.Targets), Reason: rec.Reason})
		switch rec.State {
		case "completed":
		case "unrecoverable", "incomplete", "unknown":
			out.Attention = true
			open++
		default:
			open++
		}
	}
	for _, b := range r.Blocked {
		reserves := v.Text("Nein")
		if b.ReservesTargets {
			reserves = v.Text("Ja")
		}
		out.Blocked = append(out.Blocked, browserRecoveryBlock{Reason: b.Reason, Since: v.Date(b.Since), Reserves: reserves})
		out.Attention = true
	}
	if r.UnidentifiedDrives != nil {
		out.Unidentified = v.Number(*r.UnidentifiedDrives)
		out.Attention = out.Attention || *r.UnidentifiedDrives > 0
	}
	switch {
	case out.Attention:
		out.Summary = v.Text("Braucht Aufmerksamkeit")
	case open > 0:
		out.Summary = v.Text("Ersatz läuft")
	case !r.Definitive:
		out.Summary = v.Text("Nicht bestätigt")
	default:
		out.Summary = v.Text("Kein Ersatz offen")
	}
	return out
}

type browserStorageSet struct {
	Name, Members, Parity, Raw, Usable, Used string
	UsedPct                                  int
	HasUsage                                 bool
}

type browserStorageDevice struct {
	Slot              int
	State, StateKey   string
	Replacement       bool
	Size, Free, Model string
	Used              string
	UsedPct           int
	HasUsage          bool
	Read, Write       string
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
			d.Read, d.Write = v.Text("Nicht gemessen"), v.Text("Nicht gemessen")
			if device.ReadBps != nil {
				d.Read = v.size(float64(*device.ReadBps)) + "/s"
			}
			if device.WriteBps != nil {
				d.Write = v.size(float64(*device.WriteBps)) + "/s"
			}
			if device.SizeBytes != nil && device.FreeBytes != nil {
				d.HasUsage = true
				d.Used = v.size(float64(*device.SizeBytes - *device.FreeBytes))
				d.UsedPct = int((*device.SizeBytes - *device.FreeBytes) * 100 / *device.SizeBytes)
			}
			if d.Replacement {
				v.Storage.Replacement++
			}
			v.Storage.Devices = append(v.Storage.Devices, d)
		}
	}
	if obs.Pool != nil && now.Sub(obs.ObservedAt) <= storageObservationLifetime {
		v.Storage.Pool = poolView(v, obs)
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

func yesNo(v browserView, b *bool) string {
	switch {
	case b == nil:
		return v.Text("Unbekannt")
	case *b:
		return v.Text("Ja")
	}
	return v.Text("Nein")
}

func countText(v browserView, n *int) string {
	if n == nil {
		return v.Text("Unbekannt")
	}
	return v.Number(*n)
}

// poolView derives set level numbers only from reported member facts. Parity
// is shown only when the engine confirmed it; otherwise the usable capacity is
// not computed rather than guessed.
func poolView(v browserView, obs storageObservation) *browserStoragePool {
	p := obs.Pool
	out := &browserStoragePool{Engine: p.Engine, ReadQuorum: yesNo(v, p.ReadQuorum), WriteQuorum: yesNo(v, p.WriteQuorum), Missing: countText(v, p.MissingDrives), Unavailable: countText(v, p.UnavailableDrives)}
	if p.Version != "" {
		out.Engine += " " + p.Version
	}
	if p.Recovery != nil {
		out.Recovery = recoveryView(v, p.Recovery)
	}
	out.Buckets, out.Objects, out.DataSize, out.Usable = countText(v, intPtr(p.Buckets)), countText(v, intPtr(p.Objects)), v.Text("Unbekannt"), v.Text("Unbekannt")
	if p.DataBytes != nil {
		out.DataSize = v.size(float64(*p.DataBytes))
	}
	if p.UsableBytes != nil {
		out.Usable = v.size(float64(*p.UsableBytes))
	}
	switch {
	case p.Ready == nil:
		out.Status = v.Text("Unbekannt")
	case *p.Ready:
		out.Status = v.Text("Bereit")
	default:
		out.Status = v.Text("Nicht bereit")
	}
	bySlot := map[int]storageDevice{}
	for _, d := range obs.Devices {
		bySlot[d.Slot] = d
	}
	for i, set := range p.Sets {
		s := browserStorageSet{Name: v.Text("Set") + " " + v.Number(i+1), Members: v.Number(len(set.Slots)), Parity: v.Text("Nicht bestätigt")}
		var raw, used, smallest uint64
		complete := true
		for _, slot := range set.Slots {
			d := bySlot[slot]
			if d.SizeBytes == nil || d.FreeBytes == nil {
				complete = false
				continue
			}
			raw += *d.SizeBytes
			used += *d.SizeBytes - *d.FreeBytes
			if smallest == 0 || *d.SizeBytes < smallest {
				smallest = *d.SizeBytes
			}
		}
		s.Raw, s.Usable = v.Text("Unbekannt"), v.Text("Unbekannt")
		if complete && raw > 0 {
			s.Raw, s.Used, s.HasUsage = v.size(float64(raw)), v.size(float64(used)), true
			s.UsedPct = int(used * 100 / raw)
			if set.Parity != nil {
				s.Usable = v.size(float64(smallest * uint64(len(set.Slots)-*set.Parity)))
			}
		}
		if set.Parity != nil {
			s.Parity = v.Number(*set.Parity)
		}
		if len(p.Sets) == 1 && p.UsableBytes != nil {
			s.Usable = out.Usable
		}
		out.Sets = append(out.Sets, s)
	}
	return out
}

func intPtr(n *uint64) *int {
	if n == nil || *n > 1<<40 {
		return nil
	}
	i := int(*n)
	return &i
}
