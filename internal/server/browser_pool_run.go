package server

import (
	"context"
	"slices"
	"time"

	"ur-backupos/internal/storageprov"
)

const (
	// poolAnswer is how long the helper may take to pick up a request.
	poolAnswer = 90 * time.Second
	// poolReadyFor is how long a finished pool is announced as new.
	poolReadyFor = time.Hour
)

// poolAsked is the request that the helper has not answered yet.
type poolAsked struct {
	action, digest string
	at             time.Time
}

func (st poolStatus) failed(step string) poolStatus {
	st.State = "failed"
	st.Step = step
	st.Error = ""
	return st
}

// look is the last answer of the helper, or the request it has not answered.
func (h *poolHandoff) look(now time.Time) (poolStatus, bool) {
	h.mu.Lock()
	asked := h.asked
	h.mu.Unlock()
	st, ok := h.readStatus()
	if asked.action != "" && (!ok || st.At.Before(asked.at)) {
		st = poolStatus{State: "running", Step: storageprov.StepCheck, At: asked.at, Digest: asked.digest, Action: asked.action, Started: asked.at}
		if now.Sub(asked.at) > poolAnswer {
			st = st.failed("silent")
		}
		return st, true
	}
	if !ok {
		return st, false
	}
	if age := now.Sub(st.At); st.State == "running" && (age < -time.Minute || age >= poolSetupLimit) {
		st = st.failed("interrupted")
	}
	return st, true
}

// browserPoolRun is the creation or the rebuild of the pool, while it runs and
// after it failed.
type browserPoolRun struct {
	Title, Now         string
	Running, Failed    bool
	Steps              []browserUpdateStep
	Disk, Disks        int
	Started, Lasted    string
	Problem, Technical string
}

type poolStepText struct{ step, text, problem string }

var poolSteps = []poolStepText{
	{storageprov.StepCheck, "Platten prüfen", "Die Platten passen nicht mehr zum bestätigten Plan. Es wurde nichts verändert."},
	{storageprov.StepStop, "Speicher anhalten", "Der Speicher ließ sich nicht anhalten. Die Platten wurden nicht verändert."},
	{storageprov.StepRelease, "Alte Platten freigeben", "Die Platten ließen sich nicht freigeben."},
	{storageprov.StepDisks, "Platten verschlüsseln und formatieren", "Eine Platte ließ sich nicht einrichten."},
	{storageprov.StepBoot, "Pool für den Neustart eintragen", "Der Pool ließ sich nicht dauerhaft eintragen."},
	{storageprov.StepService, "Speicher starten", "Die Platten sind eingerichtet, aber der Speicher ist nicht gestartet."},
	{storageprov.StepBundle, "Rettungsbündel schreiben", "Der Pool ist bereit, aber das Rettungsbündel fehlt."},
	{storageprov.StepReady, "Auf den Speicher warten", "Der Pool ist eingerichtet, aber der Speicher antwortet nicht."},
}

func poolRunView(v browserView, st poolStatus, now time.Time) *browserPoolRun {
	reset := st.Action == "reset"
	run := &browserPoolRun{Title: v.Text("Pool wird angelegt"), Running: st.State == "running", Failed: st.State != "running" && st.State != "done", Technical: st.Error}
	if reset {
		run.Title = v.Text("Pool wird neu aufgesetzt")
	}
	if !st.Started.IsZero() {
		run.Started = v.Date(st.Started)
		end := st.At
		if run.Running {
			end = now
		}
		run.Lasted = shortDuration(max(0, end.Sub(st.Started)))
	}
	steps := poolSteps
	if !reset {
		steps = slices.DeleteFunc(slices.Clone(steps), func(s poolStepText) bool {
			return s.step == storageprov.StepStop || s.step == storageprov.StepRelease
		})
	}
	at := slices.IndexFunc(steps, func(s poolStepText) bool { return s.step == st.Step })
	if run.Running && at < 0 {
		at = 0 // a helper that names no step
	}
	for i, s := range steps {
		step := browserUpdateStep{Text: s.text}
		switch {
		case i < at:
			step.State = "done"
		case i == at && run.Running:
			step.State, run.Now = "now", v.Text(s.text)
			if st.Disks > 0 && st.Disk >= 0 && st.Disk <= st.Disks {
				run.Disk, run.Disks = st.Disk, st.Disks
				run.Now += ", " + v.Number(st.Disk) + " " + v.Text("von") + " " + v.Number(st.Disks)
			}
		case i == at:
			step.State, run.Problem = "failed", s.problem
		}
		if at >= 0 {
			run.Steps = append(run.Steps, step)
		}
	}
	if !run.Failed {
		return run
	}
	run.Title = v.Text("Pool wurde nicht angelegt")
	if reset {
		run.Title = v.Text("Pool wurde nicht neu aufgesetzt")
	}
	switch {
	case run.Problem != "":
	case st.Step == "silent":
		run.Problem = "Das System hat nicht auf die Anfrage reagiert."
	case st.Step == "interrupted":
		run.Problem = "Der Vorgang wurde unterbrochen."
	default:
		run.Problem = "Der Vorgang ist fehlgeschlagen. Einzelheiten stehen im Protokoll."
	}
	return run
}

// browserPoolNow is the pool that exists. Groups holds the disks that share
// their protection, and the reserve disks at the end.
type browserPoolNow struct {
	Health             *browserPoolHealth
	Online, Protection string
	Free, Total        string
	Groups             []browserPoolGroup
	Ready              bool // finished just now, or nothing uses it yet
	Bundle             bool // the rescue bundle is missing
	Connect            bool // the next step is the first computer
}

type browserPoolGroup struct {
	Name, Info string // empty while there is only one
	Disks      []browserPoolMember
}

type browserPoolMember struct {
	Slot, Serial, Size string
	State, StateKey    string
}

// poolNow describes the pool from its members and, where this server watches
// them, from the last look at the disks.
func (b *browserUI) poolNow(ctx context.Context, v browserView, st poolStatus, shape storageprov.Shape, members []storageprov.Member, devices []storageprov.Device, now time.Time) *browserPoolNow {
	layout := shape.Layout
	out := &browserPoolNow{Protection: v.Number(layout.Parity) + " " + v.Text("Platten")}
	if layout.Parity == 1 {
		out.Protection = v.Number(1) + " " + v.Text("Platte")
	}
	if layout.Groups > 1 {
		out.Protection += " " + v.Text("je Gruppe")
	}
	missing := map[string]string{}
	if b.poolHealth != nil {
		h := b.poolHealth.health(ctx)
		out.Health = poolHealthView(v, h)
		for _, m := range h.Missing {
			missing[m.Slot] = m.Serial
		}
	}
	open := map[string]uint64{}
	if obs, err := b.storage(ctx); err == nil && now.Sub(obs.ObservedAt) <= storageObservationLifetime {
		if free, total, ok := obs.capacity(); ok {
			out.Free, out.Total = v.size(free), v.size(total)
		}
		for _, d := range obs.Devices {
			if d.FreeBytes != nil && d.Name != "" {
				open[d.Name] = *d.FreeBytes
			}
		}
	}
	bySlot, sizes := map[string]storageprov.Member{}, map[string]uint64{}
	for _, m := range members {
		bySlot[m.Slot] = m
	}
	for _, d := range devices {
		sizes[d.Serial] = d.Size
	}
	for i, slot := range layout.SlotNames() {
		if i%layout.Width == 0 {
			out.Groups = append(out.Groups, browserPoolGroup{})
		}
		group := &out.Groups[len(out.Groups)-1]
		disk := browserPoolMember{Slot: slot, Serial: missing[slot], State: v.Text("Fehlend"), StateKey: "failed"}
		if m, ok := bySlot[slot]; ok {
			disk = browserPoolMember{Slot: slot, Serial: m.Serial, Size: v.size(float64(sizes[m.Serial])), State: v.Text("Online"), StateKey: "succeeded"}
		}
		group.Disks = append(group.Disks, disk)
	}
	if layout.Groups > 1 {
		for i := range out.Groups {
			out.Groups[i].Name = v.Text("Gruppe") + " " + v.Number(i+1)
			out.Groups[i].Info = groupInfo(v, layout, i, bySlot, open)
		}
	}
	if len(shape.Reserve) > 0 {
		group := browserPoolGroup{Name: v.Text("Reserve"), Info: v.Text("wird nicht beschrieben")}
		for _, serial := range shape.Reserve {
			disk := browserPoolMember{Slot: v.Text("Reserve"), Serial: serial, State: v.Text("Fehlend"), StateKey: "failed"}
			if size, ok := sizes[serial]; ok {
				disk.Size, disk.State, disk.StateKey = v.size(float64(size)), v.Text("Bereit"), ""
			}
			group.Disks = append(group.Disks, disk)
		}
		out.Groups = append(out.Groups, group)
	}
	out.Online = v.Number(len(bySlot)) + " " + v.Text("von") + " " + v.Number(layout.Disks())
	if st.State != "done" || len(bySlot) < layout.Disks() {
		return out
	}
	out.Bundle = st.BundleRequired
	sources, err := b.store.Sources(ctx)
	first := err == nil && len(sources) == 0
	out.Ready, out.Connect = first || now.Sub(st.At) < poolReadyFor, first && v.CanConnect
	return out
}

// groupInfo says how many disks of a group are there and, when every one of
// them is measured, how much fits into it.
func groupInfo(v browserView, layout storageprov.Layout, group int, members map[string]storageprov.Member, open map[string]uint64) string {
	online, measured, least := 0, 0, uint64(0)
	for _, slot := range layout.SlotNames()[group*layout.Width : (group+1)*layout.Width] {
		if _, ok := members[slot]; !ok {
			continue
		}
		online++
		if free, ok := open[slot]; ok {
			if measured == 0 || free < least {
				least = free
			}
			measured++
		}
	}
	info := v.Number(online) + " " + v.Text("von") + " " + v.Number(layout.Width)
	if online >= layout.MinGroupDisks() && measured == online {
		one := layout
		one.Groups = 1
		info += " · " + v.size(float64(one.Usable(least))) + " " + v.Text("frei")
	}
	return info
}
