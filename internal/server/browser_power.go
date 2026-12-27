package server

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"ur-backupos/internal/hostpower"
	"ur-backupos/internal/spool"
	"ur-backupos/internal/state"
	"ur-backupos/internal/strictjson"
	"ur-backupos/internal/sysupdate"
)

const (
	// powerWait bounds how long running jobs may hold up a restart. Afterwards
	// new jobs run again; nobody expects a restart from the day before.
	powerWait = 6 * time.Hour
	// powerAnswer is how long the system may take to go down.
	powerAnswer = 90 * time.Second
)

// powerHandoff restarts or powers off the appliance through the root helper
// urbackupos-power. It first lets running jobs finish and starts no new ones.
// The wish lives in memory only: a restarted server has nothing to continue.
type powerHandoff struct {
	dir, bootID string
	booted      time.Time
	store       *state.Store
	updates     *updateHandoff // an update waits for the jobs the same way

	mu      sync.Mutex
	pending *powerRequest
	problem string // why the last request had no effect
}

type powerRequest struct {
	action, actor string
	since, sent   time.Time // sent is zero while jobs still run
}

type browserPowerView struct {
	Ready, Sent   bool
	Booted, Since string
	Waiting, Ask  string // restart, off or update
	Running       []string
	More          int
	ActiveCount   int
	Problem       string
}

// powerUpdate is the third reason to let the jobs run dry: the switch to a
// prepared version, which the helper urbackupos-sysupdate carries out.
const powerUpdate = "update"

// powerSubject is the name in the audit ledger.
func powerSubject(action string) string {
	switch action {
	case hostpower.Off:
		return "power-off"
	case powerUpdate:
		return "update-start"
	}
	return "power-restart"
}

func newPowerHandoff(dir string, store *state.Store) (*powerHandoff, error) {
	info, err := os.Lstat(dir)
	if err != nil || !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || !info.IsDir() || info.Mode().Perm()&0o077 != 0 {
		return nil, errors.New("invalid power spool directory")
	}
	h := &powerHandoff{dir: dir, store: store}
	id, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return nil, errors.New("boot identity not readable")
	}
	h.bootID = strings.TrimSpace(string(id))
	stat, err := os.ReadFile("/proc/stat")
	if err != nil {
		return nil, errors.New("boot time not readable")
	}
	for _, line := range strings.Split(string(stat), "\n") {
		if value, ok := strings.CutPrefix(line, "btime "); ok {
			if seconds, err := strconv.ParseInt(value, 10, 64); err == nil {
				h.booted = time.Unix(seconds, 0).UTC()
			}
		}
	}
	if h.bootID == "" || h.booted.IsZero() {
		return nil, errors.New("boot time not readable")
	}
	return h, nil
}

func (h *powerHandoff) readStatus() (hostpower.Status, bool) {
	var st hostpower.Status
	data, err := spool.Read(filepath.Join(h.dir, "status.json"), 4<<10)
	if err != nil || strictjson.Decode(data, &st) != nil {
		return hostpower.Status{}, false
	}
	return st, true
}

// watch carries a pending request out. Its first look records the outcome of
// a request from before this start of the system.
func (h *powerHandoff) watch(ctx context.Context, every time.Duration, recall func(context.Context)) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	arrived := false
	for {
		if !arrived {
			arrived = h.arrive(ctx)
		}
		h.step(ctx, time.Now().UTC(), recall)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (h *powerHandoff) arrive(ctx context.Context) bool {
	st, ok := h.readStatus()
	if !ok || st.State != hostpower.Accepted || st.BootID == h.bootID {
		return true
	}
	if h.store.CompleteSystemChange(ctx, st.Actor, state.SystemChange{Subject: powerSubject(st.Action)}, true, h.booted) != nil {
		return false
	}
	return os.Remove(filepath.Join(h.dir, "status.json")) == nil
}

func (h *powerHandoff) step(ctx context.Context, now time.Time, recall func(context.Context)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	p := h.pending
	if p == nil {
		return
	}
	if !p.sent.IsZero() && p.action == powerUpdate {
		if h.updates.refused(p.sent) { // the page shows the reason, watchSystem records it
			h.pending = nil
			h.store.ReleaseIntake()
		} else if now.Sub(p.sent) > powerAnswer {
			h.giveUp(ctx, now, "Das System hat nicht auf die Anfrage reagiert. Es läuft unverändert weiter.")
		}
		return
	}
	if !p.sent.IsZero() {
		st, ok := h.readStatus()
		if ok && st.State == hostpower.Failed && st.BootID == h.bootID && !st.At.Before(p.sent) {
			if st.Error == hostpower.BusyError {
				h.giveUp(ctx, now, "Eine andere Systemaufgabe läuft noch. Bitte warten, bis sie fertig ist, und dann erneut starten.")
			} else {
				h.giveUp(ctx, now, "Das System hat die Anfrage abgelehnt. Es läuft unverändert weiter.")
			}
		} else if now.Sub(p.sent) > powerAnswer {
			h.giveUp(ctx, now, "Das System hat nicht auf die Anfrage reagiert. Es läuft unverändert weiter.")
		}
		return
	}
	if now.Sub(p.since) > powerWait {
		h.giveUp(ctx, now, "Die laufenden Aufträge wurden nicht rechtzeitig fertig. Neue Aufträge starten wieder.")
		return
	}
	recall(ctx)
	if drained, err := h.store.Drained(ctx, now); err != nil || !drained {
		return
	}
	if p.action == powerUpdate {
		if h.updates.send(sysupdate.ActionStart, p.actor, now) != nil {
			h.giveUp(ctx, now, "Anfrage konnte nicht abgelegt werden.")
			return
		}
		p.sent = now
		return
	}
	request := hostpower.Request{Action: p.action, Actor: p.actor, BootID: h.bootID, At: now}
	if spool.Write(filepath.Join(h.dir, "request.json"), request, 0o600) != nil {
		h.giveUp(ctx, now, "Anfrage konnte nicht abgelegt werden.")
		return
	}
	p.sent = now
}

// giveUp lets jobs run again; the page explains why.
func (h *powerHandoff) giveUp(ctx context.Context, now time.Time, problem string) {
	change := state.SystemChange{Subject: "power-failed", Detail: powerSubject(h.pending.action)}
	if h.pending.action == powerUpdate {
		change = state.SystemChange{Subject: "update-failed"}
	}
	_ = h.store.CompleteSystemChange(ctx, h.pending.actor, change, false, now)
	h.pending, h.problem = nil, problem
	h.store.ReleaseIntake()
}

func (h *powerHandoff) start(ctx context.Context, c state.VaultCaller, actor, action string) (int, string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.pending != nil {
		if h.pending.action == powerUpdate {
			return http.StatusConflict, "Ein Update ist schon angefordert."
		}
		return http.StatusConflict, "Ein Neustart oder Ausschalten ist schon angefordert."
	}
	if h.store.RequestSystemChange(ctx, c, state.SystemChange{Subject: powerSubject(action)}) != nil {
		return http.StatusServiceUnavailable, systemNotRecorded
	}
	h.store.HoldIntake()
	h.pending, h.problem = &powerRequest{action: action, actor: actor, since: time.Now().UTC()}, ""
	return http.StatusOK, ""
}

func (h *powerHandoff) waiting() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.pending != nil
}

func (h *powerHandoff) cancel(ctx context.Context, c state.VaultCaller) (int, string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.pending == nil {
		return http.StatusConflict, "Es ist kein Neustart angefordert."
	}
	if !h.pending.sent.IsZero() {
		return http.StatusConflict, "Das System fährt schon herunter."
	}
	change := state.SystemChange{Subject: "power-cancel", Detail: powerSubject(h.pending.action)}
	if h.pending.action == powerUpdate {
		change = state.SystemChange{Subject: "update-cancel"}
	}
	if h.store.RequestSystemChange(ctx, c, change) != nil {
		return http.StatusServiceUnavailable, systemNotRecorded
	}
	h.pending = nil
	h.store.ReleaseIntake()
	return http.StatusOK, ""
}

func (b *browserUI) powerPage(w http.ResponseWriter, r *http.Request, c state.VaultCaller, v browserView, fail func(int, string)) {
	if !v.CanManage {
		fail(http.StatusForbidden, "Neustart und Ausschalten benötigen Administratorrechte.")
		return
	}
	if (r.URL.Path == "/admin/system/power") != (r.Method == http.MethodGet) || r.URL.RawQuery != "" {
		fail(http.StatusMethodNotAllowed, "Diese Methode ist nicht verfügbar.")
		return
	}
	v.Title = "Neustart"
	v.Section = "power"
	view := &browserPowerView{}
	v.Power = view
	h := b.power
	if h == nil || b.recovery {
		v.Notice = "Neustart und Ausschalten sind auf diesem System nicht eingerichtet."
		b.render(w, http.StatusOK, v)
		return
	}
	status := http.StatusOK
	action := r.PostForm.Get("id")
	valid := action == hostpower.Restart || action == hostpower.Off
	switch r.URL.Path {
	case "/admin/system/power":
	case "/admin/system/power/ask", "/admin/system/power/start":
		if !valid {
			fail(http.StatusBadRequest, "Diese Anfrage ist ungültig.")
			return
		}
		if r.URL.Path == "/admin/system/power/ask" {
			view.Ask = action
		} else {
			status, v.Error = h.start(r.Context(), c, v.Principal.ID, action)
		}
	case "/admin/system/power/cancel":
		if status, v.Error = h.cancel(r.Context(), c); v.Error == "" {
			v.Notice = "Abgebrochen. Neue Aufträge starten wieder."
		}
	default:
		fail(http.StatusNotFound, "Diese Seite gibt es nicht.")
		return
	}
	if err := b.powerState(r.Context(), v, view); err != nil {
		fail(http.StatusServiceUnavailable, "Zustand konnte nicht geladen werden. Seite erneut öffnen.")
		return
	}
	b.render(w, status, v)
}

// powerState fills in the running jobs and what waits for them.
func (b *browserUI) powerState(ctx context.Context, v browserView, view *browserPowerView) error {
	h := b.power
	snapshot, err := b.store.Snapshot(ctx)
	if err != nil {
		return err
	}
	for _, row := range visibleBrowserJobs(snapshot, v.Principal) {
		if row.Cells[2] == "running" {
			view.Running = append(view.Running, row.ID)
		}
	}
	if view.ActiveCount = len(view.Running); view.ActiveCount > 5 {
		view.More, view.Running = view.ActiveCount-5, view.Running[:5]
	}
	view.Ready, view.Booted = true, v.Date(h.booted)
	h.mu.Lock()
	view.Problem = h.problem
	if h.pending != nil {
		view.Ask, view.Problem = "", ""
		view.Waiting, view.Since, view.Sent = h.pending.action, v.Date(h.pending.since), !h.pending.sent.IsZero()
	}
	h.mu.Unlock()
	return nil
}
