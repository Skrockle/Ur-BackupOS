package server

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"ur-backupos/internal/diskhealth"
	"ur-backupos/internal/storageprov"
)

// browserDisks is what the disks say about themselves. Every value a disk did
// not report stays empty.
type browserDisks struct {
	At    string
	Disks []browserDisk
}

type browserDisk struct {
	Name, Model, State, StateKey, At  string
	Temperature, Hours, Sectors, Worn string
	Asleep                            bool
}

// namedDisk is a disk with its place in the pool, "system" for the system disk
// or nothing for any other.
type namedDisk struct {
	diskhealth.Disk
	place string
}

func (b *browserUI) disks(now time.Time) ([]namedDisk, time.Time, bool) {
	if b.diskHealthFile == "" {
		return nil, time.Time{}, false
	}
	status, err := diskhealth.Read(b.diskHealthFile, now)
	if err != nil {
		return nil, time.Time{}, false
	}
	var health storageprov.PoolHealth
	if b.poolHealth != nil {
		b.poolHealth.mu.Lock() // the last look at the pool is good enough
		health = b.poolHealth.last
		b.poolHealth.mu.Unlock()
	}
	var out []namedDisk
	for _, d := range status.Disks {
		n := namedDisk{Disk: d}
		if d.System {
			n.place = "system"
		}
		for _, m := range health.Members {
			if d.Serial != "" && m.Serial == d.Serial {
				n.place = m.Slot
			}
		}
		out = append(out, n)
	}
	rank := func(d namedDisk) int {
		switch d.place {
		case "system":
			return 1
		case "":
			return 2
		}
		return 0
	}
	slices.SortStableFunc(out, func(a, b namedDisk) int {
		return cmp.Or(cmp.Compare(rank(a), rank(b)), strings.Compare(a.place, b.place), strings.Compare(a.Serial, b.Serial))
	})
	return out, status.At, true
}

func (d namedDisk) name(v browserView) string {
	switch {
	case d.place == "system":
		return v.Text("Systemplatte")
	case d.place != "":
		return v.Text("Platte") + " " + d.place
	case d.Serial != "":
		return d.Serial
	}
	return v.Text("Platte ohne Seriennummer")
}

func (d namedDisk) state(v browserView) (key, text string) {
	switch d.Verdict() {
	case diskhealth.Failing:
		return "failed", v.Text("Ausfall erwartet")
	case diskhealth.Worse:
		return "attention", v.Text("Auffällig")
	case diskhealth.Good:
		return "succeeded", v.Text("In Ordnung")
	}
	return "", v.Text("Keine SMART-Werte")
}

func (b *browserUI) disksView(v browserView, now time.Time) *browserDisks {
	if b.diskHealthFile == "" {
		return nil
	}
	out := &browserDisks{}
	disks, at, ok := b.disks(now)
	if !ok {
		return out
	}
	out.At = v.Date(at)
	count := func(n *uint64) string {
		if n == nil {
			return ""
		}
		return v.Number(int(*n))
	}
	for _, d := range disks {
		e := browserDisk{Name: d.name(v), Model: d.Model, Asleep: d.Asleep, Hours: count(d.Hours), Sectors: d.sectors(v)}
		e.StateKey, e.State = d.state(v)
		if !d.At.IsZero() {
			e.At = v.Date(d.At)
		}
		if d.Temperature != nil {
			e.Temperature = v.Number(*d.Temperature) + " °C"
		}
		if d.Worn != nil {
			e.Worn = v.Number(*d.Worn) + " %"
		}
		out.Disks = append(out.Disks, e)
	}
	return out
}

// sectors is empty when the disk counts none, "0" when it lost none.
func (d namedDisk) sectors(v browserView) string {
	var parts []string
	for _, c := range []struct {
		n     *uint64
		label string
	}{{d.Replaced, "ersetzt"}, {d.Unreadable, "unlesbar"}} {
		if c.n != nil && *c.n > 0 {
			parts = append(parts, v.Number(int(*c.n))+" "+v.Text(c.label))
		}
	}
	if len(parts) == 0 && (d.Replaced != nil || d.Unreadable != nil) {
		return "0"
	}
	return strings.Join(parts, ", ")
}

// detail says why a disk is not in order.
func (d namedDisk) detail(v browserView) string {
	var parts []string
	add := func(n *uint64, label string) {
		if n != nil && *n > 0 {
			parts = append(parts, v.Text(label)+": "+v.Number(int(*n)))
		}
	}
	add(d.Unreadable, "Unlesbare Sektoren")
	add(d.Replaced, "Ersetzte Sektoren")
	if d.Worn != nil && *d.Worn >= 100 {
		parts = append(parts, v.Text("Verschleiß")+": "+v.Number(*d.Worn)+" %")
	}
	return strings.Join(parts, ", ")
}

func (d namedDisk) title(v browserView) string {
	if d.Verdict() == diskhealth.Failing {
		return v.Text("Platte erwartet ihren Ausfall") + ": " + d.name(v)
	}
	return v.Text("Platte auffällig") + ": " + d.name(v)
}

func (d namedDisk) bad() bool {
	return d.Verdict() == diskhealth.Failing || d.Verdict() == diskhealth.Worse
}

// diskPoints are the open points on the overview, one for each disk that is
// not in order.
func (b *browserUI) diskPoints(v browserView, now time.Time) []browserOpenPoint {
	if !v.CanStorage {
		return nil
	}
	var out []browserOpenPoint
	disks, _, _ := b.disks(now)
	for _, d := range disks {
		if d.bad() {
			key, _ := d.state(v)
			out = append(out, browserOpenPoint{State: key, Text: d.title(v), Detail: d.detail(v), Href: "/admin/storage#storage-smart"})
		}
	}
	return out
}

// warmestDisk names the highest temperature of all disks, empty without one.
func (b *browserUI) warmestDisk(v browserView, now time.Time) string {
	warmest, out := 0, ""
	disks, _, _ := b.disks(now)
	for _, d := range disks {
		if d.Temperature != nil && *d.Temperature > warmest {
			warmest, out = *d.Temperature, v.Number(*d.Temperature)+" °C, "+d.name(v)
		}
	}
	return out
}
