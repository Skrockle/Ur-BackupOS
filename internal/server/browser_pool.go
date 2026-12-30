package server

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"os/exec"
	"time"
	"ur-backupos/internal/storageprov"
)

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

// browserPoolView is one of three things: work on the pool, the pool that
// exists, or the way to the first one.
type browserPoolView struct {
	Run    *browserPoolRun
	Now    *browserPoolNow
	Reset  *browserPoolResetView
	Choose *browserPoolLayoutView
	Create *browserPoolCreateView
}

// browserPoolCreateView offers building the first pool from a plan of
// empty disks. The disks and the choice are posted again; the server plans anew
// and compares the digest before anything is handed to the helper.
type browserPoolCreateView struct {
	Serials        []string
	Width          string // as chosen, empty for the automatic one
	Parity         int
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
	shape, known := b.poolShape()
	if st.State != "" && st.State != "done" && (len(members) < shape.Layout.Disks() || now.Sub(st.At) < 24*time.Hour) {
		view.Run = poolRunView(v, st, now)
	}
	status, asked := http.StatusOK, false
	if len(members) > 0 {
		v.Title = "Speicherpool"
		view.Now = b.poolNow(r.Context(), v, st, shape, members, devices, now)
		if known {
			status, asked = b.poolReset(r, &v, view, members, shape)
		}
	} else {
		var ok bool
		if view.Choose, ok = poolChoose(v, r, devices, posting); !ok {
			fail(http.StatusBadRequest, "Ungültiges Verwaltungsformular.")
			return
		}
		if b.poolSpool != nil {
			status, asked = b.poolCreate(r, &v, view)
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
