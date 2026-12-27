package server

import (
	"context"
	"errors"
	"fmt"
	"time"

	"ur-backupos/internal/storageprov"
)

const (
	// The engine of the appliance keeps every object on all eight disks, six
	// parts of data and two of parity (rustfs.service, EC:2).
	poolDataParts = storageprov.PoolSlots - 2
	// The pool helper is stopped after this time; a status that still says
	// running then is left over from a crash.
	poolSetupLimit = 30 * time.Minute
)

var errNoStorage = errors.New("no storage observed")

// storage is the storage observation of this server: the file of an observer
// where one is configured, otherwise what the mounted pool disks show. The
// latter needs no access to the storage engine.
func (b *browserUI) storage(ctx context.Context) (storageObservation, error) {
	if b.storageObservationFile != "" {
		return readStorageObservation(b.storageObservationFile)
	}
	if b.poolHealth == nil || b.poolInSetup() {
		return storageObservation{}, errNoStorage
	}
	h, uses, at := b.poolHealth.measured(ctx)
	if h.State == storageprov.PoolUnknown {
		return storageObservation{}, errNoStorage
	}
	obs := poolObservation(h, uses, at)
	if sampler := b.hostMetrics.Load(); sampler != nil {
		if view := sampler.View(); !view.Stale {
			for i, d := range obs.Devices {
				if r, ok := view.Devices[uses[d.Name].device]; ok && d.State == "online" {
					read, written := uint64(r.Read), uint64(r.Written)
					obs.Devices[i].ReadBps, obs.Devices[i].WriteBps = &read, &written
				}
			}
		}
	}
	return obs, nil
}

func poolObservation(h storageprov.PoolHealth, uses map[string]slotUse, at time.Time) storageObservation {
	obs := storageObservation{ObservedAt: at}
	members, missing := map[string]storageprov.Member{}, map[string]storageprov.MissingSlot{}
	for _, m := range h.Members {
		members[m.Slot] = m
	}
	for _, m := range h.Missing {
		missing[m.Slot] = m
	}
	var size, free uint64
	known := h.State != storageprov.PoolStopped
	for i := range storageprov.PoolSlots {
		name := fmt.Sprintf("s%d", i)
		d := storageDevice{Slot: i + 1, Name: name, State: "missing", Replacement: new(bool), Serial: missing[name].Serial}
		if m, ok := members[name]; ok {
			d.State, d.Serial = "online", m.Serial
			if u, ok := uses[name]; ok {
				open := u.size - u.used
				d.SizeBytes, d.FreeBytes = &u.size, &open
				// Every object needs room on each disk, so the smallest counts.
				if size == 0 {
					size, free = u.size, open
				}
				size, free = min(size, u.size), min(free, open)
			} else {
				known = false
			}
		}
		obs.Devices = append(obs.Devices, d)
	}
	if known && size > 0 {
		total, open := size*poolDataParts, free*poolDataParts
		obs.Capacity = &storageCapacity{Total: &total, Free: &open}
	}
	return obs
}

// poolInSetup reports that the pool helper is building the pool right now.
func (b *browserUI) poolInSetup() bool {
	if b.poolSpool == nil {
		return false
	}
	st, ok := b.poolSpool.readStatus()
	age := time.Since(st.At)
	return ok && st.State == "running" && age > -time.Minute && age < poolSetupLimit
}
