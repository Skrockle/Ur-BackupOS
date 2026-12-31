package server

import (
	"errors"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"

	"ur-backupos/internal/firewallprov"
	"ur-backupos/internal/spool"
	"ur-backupos/internal/state"
	"ur-backupos/internal/strictjson"
)

var errFirewallConfig = errors.New("invalid firewall spool directory")

// firewallHandoff is the only link to the root helper urbackupos-firewall: a
// private spool directory. The console never runs firewall commands.
type firewallHandoff struct{ dir string }

type firewallStatus struct {
	Actor  string              `json:"actor"`
	State  string              `json:"state"`
	Policy firewallprov.Policy `json:"policy"`
	At     time.Time           `json:"at"`
	Error  string              `json:"error"`
}

type firewallRequest struct {
	Actor  string              `json:"actor"`
	Client string              `json:"client"`
	Policy firewallprov.Policy `json:"policy"`
}

type browserFirewallView struct {
	Ready, Failed, Working bool
	State, Applied         string
	Next                   *browserSetupStep // what the first-time setup still needs
	Problem                string
	Ports                  []browserFirewallPort
}

type browserFirewallPort struct {
	Name, Label, Networks string
	Number                int
	All                   bool
	Active                []string // in force; empty means all networks
}

// firewallFields are the form fields of the firewall page.
func firewallFields(path string) ([]string, bool) {
	return []string{"csrf", "web", "web_networks", "agents", "agents_networks"}, path == "/admin/setup/firewall/apply"
}

func (h *firewallHandoff) readStatus() (firewallStatus, bool) {
	var st firewallStatus
	data, err := spool.Read(filepath.Join(h.dir, "status.json"), 4<<10)
	if err != nil || strictjson.Decode(data, &st) != nil {
		return firewallStatus{}, false
	}
	return st, true
}

func (h *firewallHandoff) report() (systemReport, bool) {
	st, ok := h.readStatus()
	if !ok || st.Actor == "" || (st.State != "saved" && st.State != "default" && st.State != "failed") {
		return systemReport{}, false
	}
	return systemReport{actor: st.Actor, change: state.SystemChange{Subject: "firewall-" + st.State}, ok: st.State != "failed", at: st.At}, true
}

func parseNetworks(text string) []string {
	return strings.FieldsFunc(text, func(r rune) bool { return strings.ContainsRune(",; \n\r\t", r) })
}

func (b *browserUI) firewallPage(w http.ResponseWriter, r *http.Request, c state.VaultCaller, v browserView, fail func(int, string)) {
	if !v.CanManage {
		fail(http.StatusForbidden, "Die Firewall-Einrichtung benötigt Administratorrechte.")
		return
	}
	if (r.URL.Path == "/admin/setup/firewall/apply") != (r.Method == http.MethodPost) || r.URL.RawQuery != "" {
		fail(http.StatusMethodNotAllowed, "Diese Methode ist nicht verfügbar.")
		return
	}
	h := b.firewall
	v.Title = "Firewall"
	v.Section = "firewall"
	view := &browserFirewallView{}
	v.Firewall = view
	if h == nil {
		v.Notice = "Die Firewall-Einrichtung ist auf diesem System nicht eingerichtet."
		b.render(w, http.StatusOK, v)
		return
	}
	view.Ready = true
	st, known := h.readStatus()
	form := st.Policy
	status, now := http.StatusOK, time.Now()
	stage := handoffStage(h.dir, handoffWait, now)
	if asked := (firewallRequest{}); stage != "" && handoffRequest(h.dir, &asked) {
		form = asked.Policy
	}
	if r.Method == http.MethodPost {
		if form, status = b.firewallApply(r, c, &v); v.Error == "" {
			http.Redirect(w, r, "/admin/setup/firewall", http.StatusSeeOther)
			return
		}
	}
	view.Ports = []browserFirewallPort{
		{Name: "web", Label: v.Text("Weboberfläche"), Number: firewallprov.WebPort, All: form.Web.All, Networks: strings.Join(form.Web.Networks, "\n"), Active: st.Policy.Web.Networks},
		{Name: "agents", Label: v.Text("Agenten"), Number: firewallprov.AgentPort, All: form.Agents.All, Networks: strings.Join(form.Agents.Networks, "\n"), Active: st.Policy.Agents.Networks},
	}
	view.State = firewallState(v, st, known)
	switch {
	case stage == handoffWorking:
		view.State, view.Working = v.Text("Wird übernommen"), true
	case stage == handoffSilent:
		view.Problem = helperSilent
	case known && st.State == "failed":
		view.Failed = r.Method == http.MethodGet
	case st.State == "saved" && st.Actor != "" && now.Sub(st.At) < freshResult:
		view.Applied, view.Next = v.Date(st.At), b.nextStep(r.Context(), v, c)
	}
	b.render(w, status, v)
}

func firewallState(v browserView, st firewallStatus, known bool) string {
	switch {
	case !known:
		return v.Text("Unbekannt")
	case st.State == "saved" && st.Policy.Web.All && st.Policy.Agents.All:
		return v.Text("Alle Netze")
	case st.State == "saved":
		return v.Text("Eingeschränkt")
	case st.State == "default":
		return v.Text("Grundregel")
	}
	return v.Text("Fehlgeschlagen")
}

// firewallApply hands a policy over that keeps the asking browser in. That is
// why there is no trial: whoever saves it has just come through it.
func (b *browserUI) firewallApply(r *http.Request, c state.VaultCaller, v *browserView) (firewallprov.Policy, int) {
	access := func(name string) firewallprov.Access {
		if r.PostForm.Get(name) == "all" {
			return firewallprov.Access{All: true}
		}
		return firewallprov.Access{Networks: parseNetworks(r.PostForm.Get(name + "_networks"))}
	}
	typed := firewallprov.Policy{Web: access("web"), Agents: access("agents")}
	policy, err := firewallprov.Normalize(typed)
	if err != nil {
		v.Error = "Die Angaben sind ungültig. Bis zu acht Netze je Zugang eintragen, zum Beispiel 192.168.1.0/24."
		return typed, http.StatusUnprocessableEntity
	}
	client, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil || !policy.Web.Allows(client.Addr()) {
		v.Error = "Damit wäre dieser Browser ausgesperrt. Das eigene Netz muss für die Weboberfläche erlaubt sein."
		return typed, http.StatusConflict
	}
	if b.store.RequestSystemChange(r.Context(), c, state.SystemChange{Subject: "firewall-apply"}) != nil {
		v.Error = systemNotRecorded
		return typed, http.StatusServiceUnavailable
	}
	request := firewallRequest{Actor: v.Principal.ID, Client: client.Addr().Unmap().String(), Policy: policy}
	if spool.Write(filepath.Join(b.firewall.dir, "request.json"), request, 0o600) != nil {
		v.Error = "Anfrage konnte nicht abgelegt werden."
		return typed, http.StatusServiceUnavailable
	}
	return policy, http.StatusOK
}

func newFirewallHandoff(dir string) (*firewallHandoff, error) {
	info, err := os.Lstat(dir)
	if err != nil || !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || !info.IsDir() || info.Mode().Perm()&0o077 != 0 {
		return nil, errFirewallConfig
	}
	return &firewallHandoff{dir: dir}, nil
}
