package server

import (
	"context"
	"errors"
	"net/http"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"ur-backupos/internal/hostpower"
	"ur-backupos/internal/state"
)

const servicesPath = "/admin/system/services"

// serviceUnits is the whole page: nothing else can be looked at. Only a unit
// with an action can be restarted, through the root helper urbackupos-power.
var serviceUnits = []struct{ unit, label, action, journal string }{
	{"urbackupos-server.service", "Verwaltung und Aufträge", hostpower.RestartServer, "server"},
	{"rustfs.service", "Speicher", hostpower.RestartStorage, "storage"},
	{"urbackupos-pool-open.service", "Platten öffnen", "", "storage"},
	{"chronyd.service", "Uhrzeit", hostpower.RestartTime, "system"},
	{"NetworkManager.service", "Netzwerk", "", "network"},
	{"nftables.service", "Firewall", "", "system"},
}

type serviceState struct {
	active, sub, result string
	conditions, loaded  bool
	since               time.Time
	restarts            int
}

type serviceReader func(context.Context) (map[string]serviceState, error)

// readServices asks systemd with fixed arguments. Reading needs no right.
func readServices(ctx context.Context) (map[string]serviceState, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	args := []string{"show", "--timestamp=unix", "--property=Id,LoadState,ActiveState,SubState,Result,ConditionResult,StateChangeTimestamp,NRestarts"}
	for _, s := range serviceUnits {
		args = append(args, s.unit)
	}
	cmd := exec.CommandContext(ctx, "/usr/bin/systemctl", args...)
	cmd.Env = []string{"PATH=/usr/bin", "LC_ALL=C"}
	out, err := cmd.Output()
	if err != nil {
		return nil, errors.New("services not readable")
	}
	return parseServices(string(out))
}

func parseServices(out string) (map[string]serviceState, error) {
	states := map[string]serviceState{}
	for _, block := range strings.Split(strings.TrimSpace(out), "\n\n") {
		p := map[string]string{}
		for _, line := range strings.Split(block, "\n") {
			key, value, _ := strings.Cut(line, "=")
			p[key] = value
		}
		s := serviceState{active: p["ActiveState"], sub: p["SubState"], result: p["Result"], conditions: p["ConditionResult"] == "yes", loaded: p["LoadState"] == "loaded"}
		s.restarts, _ = strconv.Atoi(p["NRestarts"])
		if seconds, err := strconv.ParseInt(strings.TrimPrefix(p["StateChangeTimestamp"], "@"), 10, 64); err == nil && seconds > 0 {
			s.since = time.Unix(seconds, 0).UTC()
		}
		states[p["Id"]] = s
	}
	for _, s := range serviceUnits {
		if states[s.unit].active == "" {
			return nil, errors.New("services not readable")
		}
	}
	return states, nil
}

// words says how a service is, and the colour of its label.
func (s serviceState) words() (text, tag string) {
	switch {
	case s.active == "failed":
		return "Fehler", "failed"
	case s.sub == "auto-restart":
		return "Startet nach einem Fehler neu", "attention"
	case s.active == "active" && s.sub == "exited":
		return "Aktiv", "ok"
	case s.active == "active" || s.active == "reloading":
		return "Läuft", "ok"
	case s.active == "activating":
		return "Startet", "attention"
	case s.active == "deactivating":
		return "Stoppt", "attention"
	case !s.loaded || !s.conditions:
		return "Nicht eingerichtet", ""
	}
	return "Gestoppt", "attention"
}

type browserServicesView struct {
	Rows   []browserServiceRow
	Ask    string // the action that is asked about
	Name   string // of the service in question
	Drains bool   // jobs finish first
}

type browserServiceRow struct {
	Name, State, Tag, Since, Journal, Action string
	Restarts                                 int
}

func (b *browserUI) servicesPage(w http.ResponseWriter, r *http.Request, c state.VaultCaller, v browserView, fail func(int, string)) {
	if !v.CanManage {
		fail(http.StatusForbidden, "Dienste benötigen Administratorrechte.")
		return
	}
	if (r.URL.Path == servicesPath) != (r.Method == http.MethodGet) || r.URL.RawQuery != "" {
		fail(http.StatusMethodNotAllowed, "Diese Methode ist nicht verfügbar.")
		return
	}
	v.Title = "Dienste"
	v.Section = "services"
	view := &browserServicesView{}
	v.Services, v.Power = view, &browserPowerView{}
	h := b.power
	if h == nil || b.services == nil || b.recovery {
		v.Notice = "Dienste sind auf diesem System nicht eingerichtet."
		b.render(w, http.StatusOK, v)
		return
	}
	status := http.StatusOK
	action := r.PostForm.Get("id")
	switch r.URL.Path {
	case servicesPath:
	case servicesPath + "/ask", servicesPath + "/start":
		if hostpower.Unit(action) == "" {
			fail(http.StatusBadRequest, "Diese Anfrage ist ungültig.")
			return
		}
		if r.URL.Path == servicesPath+"/ask" {
			view.Ask = action
		} else {
			status, v.Error = h.start(r.Context(), c, v.Principal.ID, action)
			v.follow(servicesPath)
		}
	case servicesPath + "/cancel":
		if status, v.Error = h.cancel(r.Context(), c); v.Error == "" {
			v.Notice = "Abgebrochen. Neue Aufträge starten wieder."
			v.follow(servicesPath)
		}
	default:
		fail(http.StatusNotFound, "Diese Seite gibt es nicht.")
		return
	}
	if err := b.powerState(r.Context(), v, v.Power); err != nil {
		fail(http.StatusServiceUnavailable, "Zustand konnte nicht geladen werden. Seite erneut öffnen.")
		return
	}
	if v.Power.Waiting != "" {
		view.Ask = ""
	}
	states, err := b.services(r.Context())
	if err != nil && v.Error == "" {
		v.Error = "Der Zustand der Dienste ist gerade nicht lesbar."
		status = http.StatusServiceUnavailable
	}
	for _, s := range serviceUnits {
		if s.action != "" && (s.action == view.Ask || s.action == v.Power.Waiting) {
			view.Name, view.Drains = v.Text(s.label), s.action != hostpower.RestartTime
		}
		if err != nil {
			continue
		}
		now := states[s.unit]
		text, tag := now.words()
		row := browserServiceRow{Name: v.Text(s.label), State: v.Text(text), Tag: tag, Journal: "/admin/system/journal?service=" + s.journal, Restarts: now.restarts}
		if !now.since.IsZero() {
			row.Since = v.Date(now.since)
		}
		// A service that is not set up has nothing to restart.
		if v.Power.Waiting == "" && text != "Nicht eingerichtet" {
			row.Action = s.action
		}
		view.Rows = append(view.Rows, row)
	}
	b.render(w, status, v)
}
