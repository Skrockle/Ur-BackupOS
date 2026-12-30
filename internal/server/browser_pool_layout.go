package server

import (
	"bytes"
	"cmp"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"ur-backupos/internal/storageprov"
)

// The step in which a pool gets its shape: disks, group width and EC level
// (docs/architecture/2026-12-30-pool-geometry.md). It observes and plans, it
// never changes a disk. The pool page shows it while there is no pool; the path
// answers its script.
const poolLayoutPath = "/admin/storage/pool/layout"

const poolLayoutDuplicate = "Seriennummer kommt mehrfach vor"

// poolSerials is the number of serials the forms of the pool accept: far more
// than any pool, and with 64 characters each still below the form limit.
func poolSerials(path, field string, n int) bool {
	return field == "serial" && n >= 1 && n <= storageprov.MaxPoolDisks && poolSerialForm(path)
}

func poolSerialForm(path string) bool {
	return path == poolLayoutPath || path == "/admin/storage/pool/plan" || path == "/admin/storage/pool/create"
}

const poolFormLimit = 96 << 10

type browserPoolLayoutView struct {
	Sizes    []browserPoolSize
	Unusable []browserPoolDisk
	OldDisks bool // disks of an earlier pool, while none is open
	Free     int
	Chosen   int
	Choice   *browserPoolChoice // nil below three disks
	Plan     *browserPoolLayoutPlan
	Error    string
	Detail   string
}

// browserPoolSize are the free disks shown with the same size.
type browserPoolSize struct {
	ID, Size string
	Disks    []browserPoolDisk
	Chosen   int
}

type browserPoolChoice struct {
	Widths  []browserPoolWidth // only when there is a choice
	Levels  []browserPoolLevel
	Level   browserPoolLevel // the chosen one
	Default int
	Groups  int
	Facts   []browserFact // groups, reserve disks, unused space
}

type browserPoolWidth struct {
	Value, Width, Groups, Reserve int
	Auto, Selected                bool
}

type browserPoolLevel struct {
	Parity, Data  int
	Usable, Share string
	Percent       int
	Selected      bool
	Default       bool
	Warning       string
}

type browserPoolLayoutPlan struct {
	Groups  []browserPoolPlanGroup
	Reserve []browserPoolLayoutSlot
	Digest  string
	targets []storageprov.Target
	shape   storageprov.Shape
}

// browserPoolDisk is one disk of the system.
type browserPoolDisk struct {
	Serial, Name, Size, Status string
	Checked                    bool
}

type browserPoolLayoutSlot struct {
	Slot, Serial, Name, Size string
}

type browserPoolPlanGroup struct {
	Number      int
	First, Last string
	Slots       []browserPoolLayoutSlot
}

// poolLayoutPage answers the script of the pool page with the figures of a
// selection, and nothing else.
func (b *browserUI) poolLayoutPage(w http.ResponseWriter, r *http.Request, v browserView, fail func(int, string)) {
	switch {
	case !v.CanStorage:
		fail(http.StatusForbidden, "Speicher benötigt Administratorrechte.")
		return
	case r.Method != http.MethodPost:
		w.Header().Set("Allow", "POST")
		fail(http.StatusMethodNotAllowed, "Diese Methode ist nicht verfügbar.")
		return
	case b.diskObserver == nil:
		fail(http.StatusServiceUnavailable, "Datenträger-Erkennung ist auf diesem System nicht eingerichtet.")
		return
	}
	devices, err := storageprov.Observe(r.Context(), b.diskObserver)
	if err != nil {
		fail(http.StatusServiceUnavailable, "Datenträger konnten nicht gelesen werden. Seite erneut öffnen.")
		return
	}
	view, ok := poolChoose(v, r, devices, false)
	if !ok {
		fail(http.StatusBadRequest, "Ungültiges Verwaltungsformular.")
		return
	}
	v.Pool = &browserPoolView{Choose: view}
	b.renderPart(w, "pool-layout-live", v)
}

// poolChoose is the step for the disks of this moment and the posted choice,
// with a plan where one is asked for. ok is false for a form no page sends.
func poolChoose(v browserView, r *http.Request, devices []storageprov.Device, plan bool) (view *browserPoolLayoutView, ok bool) {
	width, okWidth := poolNumber(r.PostForm.Get("width"))
	parity, okParity := poolNumber(r.PostForm.Get("parity"))
	preselected, okDefault := poolNumber(r.PostForm.Get("default"))
	if !okWidth || !okParity || !okDefault {
		return nil, false
	}
	if parity == preselected {
		parity = 0 // the preselection was left alone, so it follows the disks
	}
	view = &browserPoolLayoutView{}
	serials := r.PostForm["serial"]
	chosen := view.list(v, devices, serials)
	level, possible := view.choose(v, chosen, width, parity)
	switch {
	case !plan:
	case len(chosen) != len(serials):
		view.Error = "Mindestens eine gewählte Platte ist nicht mehr verfügbar. Auswahl prüfen."
	case !possible:
		view.Error = "Mindestens drei Platten wählen."
	default:
		view.plan(v, devices, chosen, level)
	}
	return view, true
}

// poolNumber reads an optional small number; empty is 0.
func poolNumber(s string) (int, bool) {
	if s == "" {
		return 0, true
	}
	n, err := strconv.Atoi(s)
	return n, err == nil && n >= 0 && n <= storageprov.MaxPoolDisks && strconv.Itoa(n) == s
}

// list sorts the disks into free ones by size and unusable ones with the
// reason, and returns the chosen free ones in the order of the system.
func (view *browserPoolLayoutView) list(v browserView, devices []storageprov.Device, serials []string) (chosen []storageprov.Device) {
	seen, wanted := map[string]int{}, map[string]bool{}
	for _, d := range devices {
		seen[d.Serial]++
	}
	for _, s := range serials {
		wanted[s] = true
	}
	var free []storageprov.Device
	for _, d := range devices {
		if d.Type != "disk" {
			continue
		}
		reason := ""
		switch {
		case d.Serial == "" || !serialAllowed(d.Serial) || d.Size == 0:
			reason = v.Text("Keine verwendbare Seriennummer")
		case seen[d.Serial] > 1:
			reason = v.Text(poolLayoutDuplicate)
		case d.ReadOnly || d.Removable:
			reason = v.Text("Schreibgeschützt oder Wechseldatenträger")
		case diskInUse(d):
			reason = v.Text("In Benutzung (eingehängt oder geöffnet)")
		case d.FSType == "crypto_LUKS" && len(d.Children) == 0:
			view.OldDisks = true
			reason = v.Text("Enthält verschlüsselte Daten, etwa von einem alten Pool (wird nie überschrieben)")
		case len(d.Children) > 0 || d.FSType != "" || d.PTType != "":
			reason = v.Text("Enthält Partitionen oder Dateisystem (wird nie überschrieben)")
		}
		if reason != "" {
			view.Unusable = append(view.Unusable, browserPoolDisk{Serial: d.Serial, Name: d.Name, Size: v.size(float64(d.Size)), Status: reason})
			continue
		}
		free = append(free, d)
		if wanted[d.Serial] {
			chosen = append(chosen, d)
		}
	}
	view.Free, view.Chosen = len(free), len(chosen)
	// Equal size means equal text: models of "16 TB" differ by a few bytes.
	bySize := slices.Clone(free)
	slices.SortStableFunc(bySize, func(a, b storageprov.Device) int { return cmp.Compare(b.Size, a.Size) })
	for _, d := range bySize {
		size := v.size(float64(d.Size))
		if n := len(view.Sizes); n == 0 || view.Sizes[n-1].Size != size {
			view.Sizes = append(view.Sizes, browserPoolSize{ID: "size-" + strconv.Itoa(n), Size: size})
		}
		group := &view.Sizes[len(view.Sizes)-1]
		group.Disks = append(group.Disks, browserPoolDisk{Serial: d.Serial, Name: d.Name, Size: size, Checked: wanted[d.Serial]})
		if wanted[d.Serial] {
			group.Chosen++
		}
	}
	return chosen
}

// choose shows every level for the chosen disks. All figures come from
// storageprov.Levels; a level or width that no longer fits falls back to the
// preselected one.
func (view *browserPoolLayoutView) choose(v browserView, chosen []storageprov.Device, width, parity int) (storageprov.Level, bool) {
	sizes := make([]uint64, len(chosen))
	for i, d := range chosen {
		sizes[i] = d.Size
	}
	offer := storageprov.Levels(sizes, width)
	if len(offer.Levels) == 0 {
		return storageprov.Level{}, false
	}
	first := offer.Levels[0]
	c := &browserPoolChoice{Groups: first.Layout.Groups}
	groups := fmt.Sprintf(v.Text("Eine Gruppe mit %d Platten"), offer.Width)
	if c.Groups > 1 {
		groups = fmt.Sprintf(v.Text("%d Gruppen mit je %d Platten"), c.Groups, offer.Width)
	}
	c.Facts = []browserFact{{Label: "Aufteilung", Value: groups}}
	if n := len(first.Reserve); n > 0 {
		c.Facts = append(c.Facts, browserFact{Label: "Reserve", Value: fmt.Sprintf(v.Text("%d übrig, werden nicht beschrieben"), n)})
	}
	if first.Unused > 0 {
		c.Facts = append(c.Facts, browserFact{Label: "Ungenutzt", Value: fmt.Sprintf(v.Text("%s, weil die kleinste Platte für alle zählt"), v.size(float64(first.Unused)))})
	}
	if len(offer.Widths) > 1 {
		chose := width == offer.Width
		c.Widths = append(c.Widths, browserPoolWidth{Width: offer.Auto, Groups: len(sizes) / offer.Auto, Reserve: len(sizes) % offer.Auto, Auto: true, Selected: !chose})
		for _, w := range offer.Widths {
			c.Widths = append(c.Widths, browserPoolWidth{Value: w, Width: w, Groups: len(sizes) / w, Reserve: len(sizes) % w, Selected: chose && w == width})
		}
	}
	picked := slices.IndexFunc(offer.Levels, func(l storageprov.Level) bool { return l.Layout.Parity == parity })
	if picked < 0 {
		picked = slices.IndexFunc(offer.Levels, func(l storageprov.Level) bool { return l.Preselected })
	}
	for i, l := range offer.Levels {
		share := offer.Share(l)
		row := browserPoolLevel{
			Parity: l.Layout.Parity, Data: l.Layout.Width - l.Layout.Parity,
			Usable: v.size(float64(l.Usable)), Share: v.Decimal(share, 0) + " %", Percent: int(share + .5),
			Selected: i == picked, Default: l.Preselected,
		}
		switch {
		case l.OneFailure:
			row.Warning = v.Text("Fallen zwei Platten derselben Gruppe aus, gehen Backups im ganzen Pool verloren.")
		case l.Half:
			row.Warning = fmt.Sprintf(v.Text("Zum Starten und Schreiben dürfen je Gruppe höchstens %d Platten fehlen."), l.Layout.Width-l.Layout.MinGroupDisks())
		}
		c.Levels = append(c.Levels, row)
		if l.Preselected {
			c.Default = l.Layout.Parity
		}
	}
	c.Level = c.Levels[picked]
	view.Choice = c
	return offer.Levels[picked], true
}

// plan shows exactly what would happen. It changes nothing.
func (view *browserPoolLayoutView) plan(v browserView, devices, chosen []storageprov.Device, level storageprov.Level) {
	shape := storageprov.Shape{Layout: level.Layout}
	out := &browserPoolLayoutPlan{}
	row := func(slot string, d storageprov.Device) browserPoolLayoutSlot {
		return browserPoolLayoutSlot{Slot: slot, Serial: d.Serial, Name: d.Name, Size: v.size(float64(d.Size))}
	}
	for _, i := range level.Reserve {
		shape.Reserve = append(shape.Reserve, chosen[i].Serial)
		out.Reserve = append(out.Reserve, row("", chosen[i]))
	}
	names := level.Layout.SlotNames()
	targets := make([]storageprov.Target, len(names))
	for i, name := range names {
		d := chosen[level.Slots[i]]
		targets[i] = storageprov.Target{Slot: name, Serial: d.Serial}
		if i%level.Layout.Width == 0 {
			out.Groups = append(out.Groups, browserPoolPlanGroup{Number: len(out.Groups) + 1, First: name})
		}
		group := &out.Groups[len(out.Groups)-1]
		group.Last, group.Slots = name, append(group.Slots, row(name, d))
	}
	plan, err := storageprov.PlanPool(devices, targets, shape)
	if err != nil {
		view.Error = "Der Plan ist nicht möglich: Mindestens ein Datenträger ist belegt, ungeeignet oder nicht eindeutig."
		view.Detail = err.Error()
		return
	}
	out.Digest, out.targets, out.shape = plan.Digest, targets, plan.Shape
	view.Plan = out
}

// renderPart answers a script with one part of a page.
func (b *browserUI) renderPart(w http.ResponseWriter, name string, v browserView) {
	var buf bytes.Buffer
	if browserTemplates.ExecuteTemplate(&buf, name, v) != nil {
		http.Error(w, v.Text("Ansicht nicht verfügbar"), http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = buf.WriteTo(w)
}
