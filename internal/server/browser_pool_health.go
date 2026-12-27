package server

import (
	"context"
	"path/filepath"
	"slices"
	"strconv"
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
	observe func(context.Context) storageprov.PoolHealth
	// full is how full the fullest mounted disk is, in percent; negative when
	// unknown. The pool fills all disks alike.
	full func(storageprov.PoolHealth) int
	wait time.Duration
	now  func() time.Time

	mu      sync.Mutex
	last    storageprov.PoolHealth
	used    int
	at      time.Time // start of the observation behind last
	running chan struct{}
	since   time.Time
}

func newPoolHealthWatch(r storageprov.Runner, slotList, mountRoot string) *poolHealthWatch {
	return &poolHealthWatch{wait: poolHealthWait, now: time.Now, observe: func(ctx context.Context) storageprov.PoolHealth {
		return storageprov.ObservePoolHealth(ctx, r, slotList, mountRoot)
	}, full: func(h storageprov.PoolHealth) int { return fullestSlot(h, mountRoot, mountUse) }}
}

func fullestSlot(h storageprov.PoolHealth, mountRoot string, use func(string) (used, size uint64, err error)) int {
	most := -1
	if h.State == storageprov.PoolUnknown {
		return most
	}
	for i := range storageprov.PoolSlots {
		slot := "s" + strconv.Itoa(i)
		if slices.ContainsFunc(h.Missing, func(m storageprov.MissingSlot) bool { return m.Slot == slot }) {
			continue
		}
		if used, size, err := use(filepath.Join(mountRoot, slot)); err == nil && size > 0 {
			most = max(most, int(used*100/size))
		}
	}
	return most
}

// fullest is the filling from the same observation as health.
func (p *poolHealthWatch) fullest(ctx context.Context) (int, bool) {
	if p.health(ctx).State == storageprov.PoolUnknown {
		return 0, false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return max(p.used, 0), p.used >= 0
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
			h, used := p.observe(context.Background()), -1
			if p.full != nil {
				used = p.full(h)
			}
			p.mu.Lock()
			p.last, p.used, p.at, p.running = h, used, now, nil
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
	case storageprov.PoolNoReserve:
		out.State, out.Text = "failed", v.Text("Keine Reserve mehr, ein weiterer Ausfall stoppt den Speicher")
	case storageprov.PoolStopped:
		out.State, out.Text = "failed", v.Text("Speicher gestoppt")
	default:
		out.Text = v.Text("Plattenzustand nicht bekannt")
		return out
	}
	out.InUse = v.Number(h.Mounted) + " " + v.Text("von") + " " + v.Number(storageprov.PoolSlots) + " " + v.Text("Platten in Benutzung")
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
	if b.poolHealth == nil || !v.CanStorage {
		return nil
	}
	h := poolHealthView(v, b.poolHealth.health(ctx))
	if h.State != "attention" && h.State != "failed" {
		return nil
	}
	return []browserOpenPoint{{h.State, h.Text, h.detail(), "/admin/storage"}}
}
