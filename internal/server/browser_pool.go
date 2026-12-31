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

type browserPoolSlot struct {
	Slot, Serial, Size string
}

// browserPoolView is one of three things: work on the pool, the pool that
// exists, or the way to the first one.
type browserPoolView struct {
	Run    *browserPoolRun
	Now    *browserPoolNow
	Reset  *browserPoolResetView
	Choose *browserPoolChoose

	Slots    []browserPoolSlot // of the plan
	Digest   string
	Capacity string
	Create   *browserPoolCreateView
}

// browserPoolCreateView offers building the first pool from a plan of eight
// empty disks. The serials are posted again in slot order; the server plans
// anew and compares the digest before anything is handed to the helper.
type browserPoolCreateView struct {
	Serials        []string
	Digest, Phrase string
}

func (b *browserUI) poolPage(w http.ResponseWriter, r *http.Request, v browserView, fail func(int, string)) {
	const page = "/admin/storage/pool"
	if !v.CanStorage {
		fail(http.StatusForbidden, "Speicher benötigt Administratorrechte.")
		return
	}
	posting := r.URL.Path != page
	if posting != (r.Method == http.MethodPost) {
		w.Header().Set("Allow", map[bool]string{true: "POST", false: "GET"}[posting])
		fail(http.StatusMethodNotAllowed, "Diese Methode ist nicht verfügbar.")
		return
	}
	v.Title = "Speicherpool einrichten"
	v.Section = "storage"
	view := &browserPoolView{}
	v.Pool = view
	now := time.Now().UTC()
	var st poolStatus
	if b.poolSpool != nil {
		st, _ = b.poolSpool.look(now)
	}
	if st.State == "running" {
		// The disks change hands right now; nothing else is offered.
		view.Run = poolRunView(v, st, now)
		v.Title = view.Run.Title
		v.LiveView = "/admin/storage/pool"
		status := http.StatusOK
		if posting {
			v.Error, status = "Ein Auftrag läuft bereits.", http.StatusConflict
		}
		b.render(w, status, v)
		return
	}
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
	var members []storageprov.Member
	if b.poolSpool != nil {
		if members, err = storageprov.PoolMembers(devices, b.poolSpool.mountRoot); err != nil {
			v.Error = "Datenträger konnten nicht gelesen werden. Seite erneut öffnen."
			b.render(w, http.StatusServiceUnavailable, v)
			return
		}
	}
	if st.State != "" && st.State != "done" && (len(members) < storageprov.PoolSlots || now.Sub(st.At) < 24*time.Hour) {
		view.Run = poolRunView(v, st, now)
	}
	status, asked := http.StatusOK, false
	if len(members) > 0 {
		v.Title = "Speicherpool"
		view.Now = b.poolNow(r.Context(), v, st, members, devices, now)
		status, asked = b.poolReset(r, &v, view, members)
	} else {
		serials := r.PostForm["serial"]
		view.Choose = poolChoose(v, devices, serials)
		if posting {
			b.buildPoolPlan(v, devices, serials, view)
		}
		if b.poolSpool != nil {
			status, asked = b.poolCreate(r, &v, view, serials)
		}
	}
	if asked {
		http.Redirect(w, r, page, http.StatusSeeOther)
		return
	}
	b.render(w, status, v)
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
		view.Choose.Error = "Es müssen genau acht Datenträger gewählt werden (sechs Daten- plus zwei Paritätsanteile, zwei Ausfälle sind verkraftbar)."
		return
	}
	targets := make([]storageprov.Target, 0, poolSlots)
	for i, s := range serials {
		targets = append(targets, storageprov.Target{Slot: fmt.Sprintf("s%d", i), Serial: s})
	}
	plan, err := storageprov.BuildPlan(devices, targets)
	if err != nil {
		view.Choose.Error = "Der Plan ist nicht möglich: Mindestens ein Datenträger ist belegt, ungeeignet oder nicht eindeutig."
		view.Choose.Detail = strings.TrimSpace(err.Error())
		return
	}
	// Building a pool never overwrites an old volume, so there is nothing to plan.
	if slices.ContainsFunc(plan.Slots, func(sp storageprov.SlotPlan) bool { return sp.Disposition != storageprov.Blank }) {
		view.Choose.Error = "Der Plan ist nicht möglich: Mindestens ein Datenträger ist belegt, ungeeignet oder nicht eindeutig."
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
