package server

import (
	"bufio"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"ur-backupos/internal/hostsetup"
	"ur-backupos/internal/spool"
	"ur-backupos/internal/state"
	"ur-backupos/internal/strictjson"
)

// hostHandoff is the only link to the root helper urbackupos-host: a private
// spool directory. The console never sets name, zone or clock itself.
type hostHandoff struct {
	dir   string
	clock func() (clockState, bool)
}

type clockState struct {
	Synchronized bool
	MaxError     time.Duration
}

type hostStatus struct {
	Actor string          `json:"actor"`
	State string          `json:"state"`
	Setup hostsetup.Setup `json:"setup"`
	At    time.Time       `json:"at"`
	Error string          `json:"error"`
}

type hostRequest struct {
	Actor string          `json:"actor"`
	Setup hostsetup.Setup `json:"setup"`
}

type browserHostView struct {
	Ready, Failed, Working        bool
	Applied, Problem              string
	Now, Clock, MaxError, Servers string
	Moved                         string // the page under its new name
	Form                          hostsetup.Setup
	Zones                         []string
	Next                          *browserSetupStep // what the first-time setup still needs
}

func newHostHandoff(dir string) (*hostHandoff, error) {
	info, err := os.Lstat(dir)
	if err != nil || !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || !info.IsDir() || info.Mode().Perm()&0o077 != 0 {
		return nil, errors.New("invalid host spool directory")
	}
	return &hostHandoff{dir: dir, clock: readClock}, nil
}

// hostFields are the form fields of the page.
func hostFields(path string) ([]string, bool) {
	return []string{"csrf", "name", "zone", "servers"}, path == "/admin/system/host/apply"
}

func (h *hostHandoff) readStatus() (hostStatus, bool) {
	var st hostStatus
	data, err := spool.Read(filepath.Join(h.dir, "status.json"), 4<<10)
	if err != nil || strictjson.Decode(data, &st) != nil {
		return hostStatus{}, false
	}
	return st, true
}

func (h *hostHandoff) report() (systemReport, bool) {
	st, ok := h.readStatus()
	if !ok || st.Actor == "" || (st.State != "saved" && st.State != "failed") {
		return systemReport{}, false
	}
	return systemReport{actor: st.Actor, change: state.SystemChange{Subject: "host-" + st.State}, ok: st.State == "saved", at: st.At}, true
}

// zone is the time zone of the appliance for every date in the console.
func (b *browserUI) zone() *time.Location {
	if b.hostSetup != nil {
		if st, ok := b.hostSetup.readStatus(); ok {
			if loc, err := time.LoadLocation(st.Setup.Zone); err == nil {
				return loc
			}
		}
	}
	return time.UTC
}

// zoneNames lists the zones of the system, with the current one in any case.
func zoneNames(current string) []string {
	names := map[string]bool{"UTC": true, current: true}
	if f, err := os.Open("/usr/share/zoneinfo/zone.tab"); err == nil {
		defer f.Close()
		for lines := bufio.NewScanner(f); lines.Scan(); {
			if fields := strings.Split(lines.Text(), "\t"); len(fields) > 2 && !strings.HasPrefix(fields[0], "#") {
				names[fields[2]] = true
			}
		}
	}
	delete(names, "")
	out := make([]string, 0, len(names))
	for name := range names {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

func (b *browserUI) hostPage(w http.ResponseWriter, r *http.Request, c state.VaultCaller, v browserView, fail func(int, string)) {
	if !v.CanManage {
		fail(http.StatusForbidden, "Name und Zeit benötigen Administratorrechte.")
		return
	}
	if (r.URL.Path == "/admin/system/host") != (r.Method == http.MethodGet) || (r.Method == http.MethodPost && r.URL.Path != "/admin/system/host/apply") || r.URL.RawQuery != "" {
		fail(http.StatusMethodNotAllowed, "Diese Methode ist nicht verfügbar.")
		return
	}
	v.Title = "Name und Zeit"
	v.Section = "host"
	view := &browserHostView{}
	v.Host = view
	h := b.hostSetup
	if h == nil {
		v.Notice = "Name und Zeit sind auf diesem System nicht einstellbar."
		b.render(w, http.StatusOK, v)
		return
	}
	st, known := h.readStatus()
	if !known {
		st.Setup = hostsetup.Default()
	}
	view.Ready, view.Form = true, st.Setup
	status, now := http.StatusOK, time.Now()
	stage := handoffStage(h.dir, handoffWait, now)
	if asked := (hostRequest{}); stage != "" && handoffRequest(h.dir, &asked) {
		view.Form = asked.Setup
	}
	if r.Method == http.MethodPost {
		// Under its old name this page ends here: the link leads on.
		if view.Form, status = b.hostApply(r, c, &v); v.Error == "" && view.Moved == "" {
			http.Redirect(w, r, "/admin/system/host", http.StatusSeeOther)
			return
		}
	}
	switch {
	case view.Moved != "":
	case stage == handoffWorking:
		view.Working = true
	case stage == handoffSilent:
		view.Problem = helperSilent
	case known && st.State == "failed":
		view.Failed = r.Method == http.MethodGet
	case known && st.State == "saved" && st.Actor != "" && now.Sub(st.At) < freshResult:
		view.Applied, view.Next = v.Date(st.At), b.nextStep(r.Context(), v, c)
	}
	view.Servers, view.Zones = strings.Join(view.Form.Servers, "\n"), zoneNames(view.Form.Zone)
	view.Now, view.Clock = v.Date(time.Now()), v.Text("Unbekannt")
	if clock, ok := h.clock(); ok {
		view.Clock = v.Text("Nicht synchron")
		if clock.Synchronized {
			view.Clock, view.MaxError = v.Text("Synchron"), v.Number(clock.MaxError.Milliseconds()+1)+" ms"
		}
	}
	b.render(w, status, v)
}

func (b *browserUI) hostApply(r *http.Request, c state.VaultCaller, v *browserView) (hostsetup.Setup, int) {
	typed := hostsetup.Setup{Name: r.PostForm.Get("name"), Zone: r.PostForm.Get("zone"), Servers: parseNetworks(r.PostForm.Get("servers"))}
	setup, err := hostsetup.Normalize(typed)
	if err != nil {
		v.Error = "Die Angaben sind ungültig. Der Name darf Buchstaben, Ziffern und Bindestriche enthalten. Bis zu vier Zeitserver als Name oder Adresse eintragen."
		return typed, http.StatusUnprocessableEntity
	}
	if b.store.RequestSystemChange(r.Context(), c, state.SystemChange{Subject: "host-apply"}) != nil {
		v.Error = systemNotRecorded
		return typed, http.StatusServiceUnavailable
	}
	if spool.Write(filepath.Join(b.hostSetup.dir, "request.json"), hostRequest{v.Principal.ID, setup}, 0o600) != nil {
		v.Error = "Anfrage konnte nicht abgelegt werden."
		return typed, http.StatusServiceUnavailable
	}
	if v.Host.Moved = movedTo(r.Host, setup.Name); v.Host.Moved != "" {
		v.Notice = "Gesendet. In wenigen Sekunden gilt nur noch der neue Name."
	}
	return setup, http.StatusOK
}
