package server

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"time"

	"ur-backupos/internal/storageprov"
)

const (
	// poolSlotList is the public slot list written when the pool is opened.
	poolSlotList = "/run/urbackupos-pool/slots.json"

	poolHealthWait     = 2 * time.Second
	poolHealthReuse    = 10 * time.Second
	poolHealthLifetime = 2 * time.Minute
)

// poolHealthWatch observes the pool disks for pages. A disk that hangs can
// block the observation for good, even after its process was killed. So at
// most one observation runs, in the background, and no page waits for longer
// than poolHealthWait. Without a recent answer the state is unknown.
type poolHealthWatch struct {
	observe  func(context.Context) storageprov.PoolHealth
	slotList string
	// use is what is occupied on one mounted slot.
	use  func(slot string) (slotUse, error)
	wait time.Duration
	now  func() time.Time

	mu      sync.Mutex
	last    storageprov.PoolHealth
	uses    map[string]slotUse
	at      time.Time // start of the observation behind last
	running chan struct{}
	since   time.Time
}

func newPoolHealthWatch(r storageprov.Runner, slotList, mountRoot string) *poolHealthWatch {
	return &poolHealthWatch{slotList: slotList, wait: poolHealthWait, now: time.Now, observe: func(ctx context.Context) storageprov.PoolHealth {
		return storageprov.ObservePoolHealth(ctx, r, slotList, mountRoot)
	}, use: func(slot string) (slotUse, error) { return mountUse(filepath.Join(mountRoot, slot)) }}
}

// slotUse is one mounted file system; device is its "major:minor".
type slotUse struct {
	used, size uint64
	device     string
}

// measured is the state with the occupied space from the same observation.
func (p *poolHealthWatch) measured(ctx context.Context) (storageprov.PoolHealth, map[string]slotUse, time.Time) {
	h := p.health(ctx)
	p.mu.Lock()
	defer p.mu.Unlock()
	if h.State == storageprov.PoolUnknown {
		return h, nil, time.Time{}
	}
	return p.last, p.uses, p.at
}

func (p *poolHealthWatch) health(ctx context.Context) storageprov.PoolHealth {
	p.mu.Lock()
	now := p.now()
	if !p.at.IsZero() && now.Sub(p.at) < poolHealthReuse {
		defer p.mu.Unlock()
		return p.last
	}
	if p.running == nil {
		done := make(chan struct{})
		p.running, p.since = done, now
		go func() {
			// Not bound to the request: its answer serves the next page too.
			h, uses := p.observe(context.Background()), map[string]slotUse{}
			for _, m := range h.Members {
				if p.use == nil {
					break
				}
				if u, err := p.use(m.Slot); err == nil && u.size > 0 && u.used <= u.size {
					uses[m.Slot] = u
				}
			}
			p.mu.Lock()
			p.last, p.uses, p.at, p.running = h, uses, now, nil
			p.mu.Unlock()
			close(done)
		}()
	}
	done, left := p.running, p.wait-now.Sub(p.since)
	p.mu.Unlock()
	if left > 0 {
		timer := time.NewTimer(left)
		defer timer.Stop()
		select {
		case <-done:
		case <-timer.C:
		case <-ctx.Done():
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.at.IsZero() || p.now().Sub(p.at) > poolHealthLifetime {
		return storageprov.PoolHealth{State: storageprov.PoolUnknown}
	}
	return p.last
}

// browserPoolHealth is what the pool disks mean for the data. State is the
// form of the mark: done, attention, failed or empty for unknown.
type browserPoolHealth struct {
	State, Text, InUse string
	Missing            []browserMissingDisk
}

type browserMissingDisk struct{ Slot, Text string }

func poolHealthView(v browserView, h storageprov.PoolHealth) *browserPoolHealth {
	out := &browserPoolHealth{}
	switch h.State {
	case storageprov.PoolComplete:
		out.State, out.Text = "done", v.Text("Alle Platten in Benutzung")
	case storageprov.PoolReduced:
		out.State, out.Text = "attention", v.Text("Eine Platte fehlt")
		if n := len(h.Missing); n > 1 {
			out.Text = fmt.Sprintf(v.Text("%d Platten fehlen"), n)
		}
	case storageprov.PoolNoReserve:
		out.State, out.Text = "failed", v.Text("Keine Reserve mehr, ein weiterer Ausfall stoppt den Speicher")
		if h.Layout.Groups > 1 {
			out.Text = v.Text("Eine Gruppe hat keine Reserve mehr, ein weiterer Ausfall dort stoppt den Speicher")
		}
	case storageprov.PoolStopped:
		out.State, out.Text = "failed", v.Text("Speicher gestoppt")
	default:
		out.Text = v.Text("Plattenzustand nicht bekannt")
		return out
	}
	out.InUse = v.Number(h.Mounted) + " " + v.Text("von") + " " + v.Number(h.Layout.Disks()) + " " + v.Text("Platten in Benutzung")
	for _, m := range h.Missing {
		d := browserMissingDisk{Slot: v.Text("Platz") + " " + m.Slot}
		// Without a recorded serial nobody knows which disk belongs there, so
		// nothing is said about it.
		switch {
		case m.Serial == "":
		case m.Attached:
			d.Text = m.Serial + ", " + v.Text("angeschlossen, aber nicht geöffnet")
		default:
			d.Text = m.Serial + ", " + v.Text("nicht gefunden")
		}
		out.Missing = append(out.Missing, d)
	}
	return out
}

// detail names up to two missing disks, otherwise how many are left.
func (h *browserPoolHealth) detail() string {
	detail := h.InUse
	if len(h.Missing) <= 2 {
		detail = ""
		for _, m := range h.Missing {
			if detail != "" {
				detail += "; "
			}
			detail += m.Slot
			if m.Text != "" {
				detail += ": " + m.Text
			}
		}
	}
	return detail
}

// poolHealthPoint is the open point on the overview. An unknown state is no
// alarm; the storage page shows it.
func (b *browserUI) poolHealthPoint(ctx context.Context, v browserView) []browserOpenPoint {
	if b.poolHealth == nil || !v.CanStorage || b.poolInSetup() {
		return nil
	}
	h := poolHealthView(v, b.poolHealth.health(ctx))
	if h.State != "attention" && h.State != "failed" {
		return nil
	}
	return []browserOpenPoint{{h.State, h.Text, h.detail(), "/admin/storage"}}
}
