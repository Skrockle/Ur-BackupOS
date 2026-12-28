package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os/exec"
	"slices"
	"strings"
	"time"
	"ur-backupos/internal/storageprov"
)

// poolSlots is the only qualified pool shape: eight disks, RustFS erasure
// set 6+2 (any two disks may fail).
const poolSlots = 8

// lsblkRunner runs exactly one fixed read-only command. The console never
// writes to disks: planning only observes; execution is a separate, privileged
// helper that is not part of this page.
type lsblkRunner struct{}

func (lsblkRunner) Run(ctx context.Context, stdin []byte, name string, args ...string) ([]byte, error) {
	if name != "lsblk" || stdin != nil {
		return nil, errors.New("command not allowed")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/lsblk", args...)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C"}
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

type browserPoolDisk struct {
	Serial, Name, Size, Status, StatusKey string
	Selectable                            bool
	Checked                               bool
}

type browserPoolSlot struct {
	Slot, Serial, Size string
}

type browserPoolView struct {
	Disks    []browserPoolDisk
	Slots    []browserPoolSlot
	Digest   string
	Capacity string
	OldDisks bool // disks of an earlier pool, while none is open
	Error    string
	Detail   string
	Required int
	Reset    *browserPoolResetView
	Create   *browserPoolCreateView
}

// browserPoolCreateView offers building the first pool from a plan of eight
// empty disks. The serials are posted again in slot order; the server plans
// anew and compares the digest before anything is handed to the helper.
type browserPoolCreateView struct {
	Serials       []string
	Digest        string
	Phrase        string
	State         string
	Running, Done bool
	Failed        bool
	Error         string
}

func (b *browserUI) poolPage(w http.ResponseWriter, r *http.Request, v browserView, fail func(int, string)) {
	if !v.CanStorage {
		fail(http.StatusForbidden, "Speicher benötigt Administratorrechte.")
		return
	}
	resetting := r.URL.Path == "/admin/storage/pool/reset"
	creating := r.URL.Path == "/admin/storage/pool/create"
	planning := r.URL.Path == "/admin/storage/pool/plan" || creating
	posting := planning || resetting
	if (!posting && r.Method != http.MethodGet) || (posting && r.Method != http.MethodPost) {
		w.Header().Set("Allow", map[bool]string{true: "POST", false: "GET"}[posting])
		fail(http.StatusMethodNotAllowed, "Diese Methode ist nicht verfügbar.")
		return
	}
	v.Title = "Speicherpool einrichten"
	v.Section = "storage"
	view := &browserPoolView{Required: poolSlots}
	v.Pool = view
	if b.diskObserver == nil {
		v.Notice = "Datenträger-Erkennung ist auf diesem System nicht eingerichtet."
		b.render(w, http.StatusOK, v)
		return
	}
	devices, err := storageprov.Observe(r.Context(), b.diskObserver)
	if err != nil {
		v.Error = "Datenträger konnten nicht gelesen werden. Seite erneut öffnen."
		b.render(w, http.StatusServiceUnavailable, v)
		return
	}
	var chosen []string
	if planning {
		chosen = r.PostForm["serial"]
	}
	for _, d := range devices {
		if d.Type != "disk" {
			continue
		}
		disk := browserPoolDisk{Serial: d.Serial, Name: d.Name, Size: v.size(float64(d.Size))}
		switch {
		case d.Serial == "" || !serialAllowed(d.Serial):
			disk.StatusKey, disk.Status = "unusable", v.Text("Keine verwendbare Seriennummer")
		case d.ReadOnly || d.Removable:
			disk.StatusKey, disk.Status = "unusable", v.Text("Schreibgeschützt oder Wechseldatenträger")
		case diskInUse(d):
			disk.StatusKey, disk.Status = "busy", v.Text("In Benutzung (eingehängt oder geöffnet)")
		case len(d.Children) == 0 && d.FSType == "" && d.PTType == "":
			disk.StatusKey, disk.Status, disk.Selectable = "free", v.Text("Frei"), true
		case d.FSType == "crypto_LUKS" && len(d.Children) == 0:
			disk.StatusKey, disk.Status = "old", v.Text("Enthält verschlüsselte Daten, etwa von einem alten Pool (wird nie überschrieben)")
			view.OldDisks = true
		default:
			disk.StatusKey, disk.Status = "signature", v.Text("Enthält Partitionen oder Dateisystem (wird nie überschrieben)")
		}
		disk.Checked = disk.Selectable && contains(chosen, d.Serial)
		view.Disks = append(view.Disks, disk)
	}
	if planning {
		b.buildPoolPlan(v, devices, chosen, view)
	}
	code := b.poolReset(r, &v, view, devices)
	if c := b.poolCreate(r, &v, view, devices, chosen, creating); c != http.StatusOK {
		code = c
	}
	b.render(w, code, v)
}

func serialAllowed(s string) bool {
	if len(s) < 4 || len(s) > 64 {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-') {
			return false
		}
	}
	return true
}

func diskInUse(d storageprov.Device) bool {
	for _, m := range d.Mounts {
		if m != "" {
			return true
		}
	}
	for _, c := range d.Children {
		if c.Type == "crypt" || c.Type == "lvm" || c.Type == "md" || diskInUse(c) {
			return true
		}
	}
	return false
}

// buildPoolPlan shows exactly what would happen. It changes nothing.
func (b *browserUI) buildPoolPlan(v browserView, devices []storageprov.Device, serials []string, view *browserPoolView) {
	if len(serials) != poolSlots {
		view.Error = "Es müssen genau acht Datenträger gewählt werden (sechs Daten- plus zwei Paritätsanteile, zwei Ausfälle sind verkraftbar)."
		return
	}
	targets := make([]storageprov.Target, 0, poolSlots)
	for i, s := range serials {
		targets = append(targets, storageprov.Target{Slot: fmt.Sprintf("s%d", i), Serial: s})
	}
	plan, err := storageprov.BuildPlan(devices, targets)
	if err != nil {
		view.Error = "Der Plan ist nicht möglich: Mindestens ein Datenträger ist belegt, ungeeignet oder nicht eindeutig."
		view.Detail = strings.TrimSpace(err.Error())
		return
	}
	// Building a pool never overwrites an old volume, so there is nothing to plan.
	if slices.ContainsFunc(plan.Slots, func(sp storageprov.SlotPlan) bool { return sp.Disposition != storageprov.Blank }) {
		view.Error = "Der Plan ist nicht möglich: Mindestens ein Datenträger ist belegt, ungeeignet oder nicht eindeutig."
		return
	}
	view.Digest = plan.Digest
	smallest := uint64(0)
	for _, sp := range plan.Slots {
		if smallest == 0 || sp.Size < smallest {
			smallest = sp.Size
		}
		view.Slots = append(view.Slots, browserPoolSlot{Slot: sp.Slot, Serial: sp.Serial, Size: v.size(float64(sp.Size))})
	}
	// Protected usable capacity is 6 of 8 of the smallest disk, before filesystem overhead.
	view.Capacity = v.size(float64(smallest * 6))
}
