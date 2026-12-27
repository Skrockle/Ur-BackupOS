package server

import (
	"cmp"
	"errors"
	"net/http"
	"slices"
	"time"

	"ur-backupos/internal/state"
)

const maxUsageMachines = 8

type browserStorageView struct {
	ObservedAt, Total, Free, HealAt, HealStatus string
	// Read, Write and Sum add up the devices; empty when one is unknown.
	Read, Write                  string
	Sum                          *browserStorageDevice
	Usage                        []browserStorageUsage
	Online, Missing, Replacement int
	Serials                      bool // the disks have serials instead of models
	Devices                      []browserStorageDevice
	Pool                         *browserStoragePool
	Health                       *browserPoolHealth
	Disks                        *browserDisks // what the disks say about themselves
}

// browserStoragePool is the engine level view. Every value the engine did not
// report stays empty and renders as unknown.
type browserStoragePool struct {
	Engine, Status, ReadQuorum, WriteQuorum, Missing, Unavailable string
	Parity, Protection                                            string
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
	Name, Serial      string
	State, StateKey   string
	Replacement       bool
	Size, Free, Model string
	Used              string
	UsedPct           int
	HasUsage          bool
	Read, Write       string
	Level             int // top of the fill in the column, 0 to 100
}

// browserStorageUsage is what one computer occupies.
type browserStorageUsage struct {
	Name, Href, Size string
	Pct              int
}

func (b *browserUI) storagePage(w http.ResponseWriter, r *http.Request, c state.VaultCaller, v browserView, fail func(int, string)) {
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
	if b.poolInSetup() {
		v.Storage.Health = &browserPoolHealth{Text: v.Text("Pool wird angelegt")}
	} else if b.poolHealth != nil {
		v.Storage.Health = poolHealthView(v, b.poolHealth.health(r.Context()))
	}
	v.Storage.Disks = b.disksView(v, time.Now())
	obs, err := b.storage(r.Context())
	if errors.Is(err, errNoStorage) {
		if b.poolHealth == nil {
			v.Notice = "Keine lokale Speicherbeobachtung konfiguriert."
		}
		b.render(w, http.StatusOK, v)
		return
	}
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
		if free, total, ok := obs.capacity(); ok {
			v.Storage.Total, v.Storage.Free = v.size(total), v.size(free)
			v.Headline = v.Storage.Free + " " + v.Text("von") + " " + v.Storage.Total + " " + v.Text("frei")
		}
		for _, device := range obs.Devices {
			d := browserStorageDevice{Slot: device.Slot, Replacement: *device.Replacement, StateKey: device.State, Model: device.Model, Name: device.Name, Serial: device.Serial}
			if d.Name == "" {
				d.Name = v.Number(device.Slot)
			}
			v.Storage.Serials = v.Storage.Serials || d.Serial != ""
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
				d.Level = 100 - d.UsedPct
			}
			if d.Replacement {
				v.Storage.Replacement++
			}
			v.Storage.Devices = append(v.Storage.Devices, d)
		}
	}
	if obs.Pool != nil && now.Sub(obs.ObservedAt) <= storageObservationLifetime {
		v.Storage.Pool = poolView(v, obs)
		v.Storage.Usage = b.storageUsage(r, c, v, obs.Pool)
	}
	if now.Sub(obs.ObservedAt) <= storageObservationLifetime {
		v.Storage.sum(v, obs.Devices)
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

// capacity is what a backup can still use. Without a stated capacity it is the
// usable size the engine reports times the free share of its online disks.
func (o storageObservation) capacity() (free, total float64, ok bool) {
	if o.Capacity != nil {
		return float64(*o.Capacity.Free), float64(*o.Capacity.Total), true
	}
	if o.Pool == nil || o.Pool.UsableBytes == nil || len(o.Devices) == 0 {
		return 0, 0, false
	}
	var raw, open float64
	for _, d := range o.Devices {
		if d.State == "missing" {
			continue
		}
		if d.SizeBytes == nil || d.FreeBytes == nil {
			return 0, 0, false
		}
		raw, open = raw+float64(*d.SizeBytes), open+float64(*d.FreeBytes)
	}
	if raw <= 0 {
		return 0, 0, false
	}
	total = float64(*o.Pool.UsableBytes)
	return total * open / raw, total, true
}

// sum adds up the disks that are there. One unknown value leaves its total out.
func (s *browserStorageView) sum(v browserView, devices []storageDevice) {
	var size, free, read, write uint64
	devices = slices.DeleteFunc(slices.Clone(devices), func(d storageDevice) bool { return d.State == "missing" })
	sized, readable, writable := len(devices) > 0, len(devices) > 0, len(devices) > 0
	for _, d := range devices {
		if d.SizeBytes != nil && d.FreeBytes != nil {
			size, free = size+*d.SizeBytes, free+*d.FreeBytes
		} else {
			sized = false
		}
		if d.ReadBps != nil {
			read += *d.ReadBps
		} else {
			readable = false
		}
		if d.WriteBps != nil {
			write += *d.WriteBps
		} else {
			writable = false
		}
	}
	if readable {
		s.Read = v.size(float64(read)) + "/s"
	}
	if writable {
		s.Write = v.size(float64(write)) + "/s"
	}
	if sized && size > 0 {
		s.Sum = &browserStorageDevice{Size: v.size(float64(size)), Free: v.size(float64(free)), Used: v.size(float64(size - free)), UsedPct: int((size - free) * 100 / size)}
	}
}

// storageUsage lists the computers whose buckets nobody else uses, the largest
// first. What cannot be told apart stays in one line.
func (b *browserUI) storageUsage(r *http.Request, c state.VaultCaller, v browserView, pool *storagePool) []browserStorageUsage {
	data, err := b.machineData(r, c)
	if err != nil || pool.DataBytes == nil || *pool.DataBytes == 0 {
		return nil
	}
	observed, _ := b.observedBuckets()
	type item struct {
		name  string
		bytes uint64
	}
	var items []item
	var known uint64
	for _, m := range data.machines {
		if size, ok := data.size(b, m.ID, observed); ok {
			items, known = append(items, item{m.ID, size}), known+size
		}
	}
	if len(items) == 0 || known > *pool.DataBytes {
		return nil // nothing to tell apart, or measured at different times
	}
	slices.SortStableFunc(items, func(a, b item) int { return cmp.Compare(b.bytes, a.bytes) })
	if len(items) > maxUsageMachines {
		items = items[:maxUsageMachines]
	}
	rest := *pool.DataBytes
	line := func(name, href string, bytes uint64) browserStorageUsage {
		return browserStorageUsage{Name: name, Href: href, Size: v.size(float64(bytes)), Pct: int(float64(bytes) / float64(*pool.DataBytes) * 100)}
	}
	var out []browserStorageUsage
	for _, i := range items {
		rest -= i.bytes
		out = append(out, line(i.name, "/admin/sources/detail?id="+i.name, i.bytes))
	}
	if rest > 0 {
		out = append(out, line(v.Text("Übrige"), "", rest))
	}
	return out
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
	parity, confirmed := -1, true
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
			if parity < 0 || *set.Parity < parity {
				parity = *set.Parity
			}
		} else {
			confirmed = false
		}
		if len(p.Sets) == 1 && p.UsableBytes != nil {
			s.Usable = out.Usable
		} else if len(p.Sets) == 1 {
			out.Usable = s.Usable
		}
		out.Sets = append(out.Sets, s)
	}
	// The weakest set decides how many disks may fail.
	out.Parity = v.Text("Nicht bestätigt")
	if confirmed && parity >= 0 {
		out.Parity = v.Number(parity)
		out.Protection = out.Parity + " " + v.Text("Platten")
		if parity == 1 {
			out.Protection = out.Parity + " " + v.Text("Platte")
		}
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
