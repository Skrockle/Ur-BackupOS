package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"

	"ur-backupos/internal/firewallprov"
	"ur-backupos/internal/state"
	"ur-backupos/internal/strictjson"
)

const (
	firewallRequestName = "request.json"
	firewallStatusName  = "status.json"
)

// firewallHandoff is the only link to the privileged helper: a private spool
// directory. The console writes a small request, a root-owned systemd path
// unit starts urbackupos-firewall, which validates it again and writes the
// status. The console itself never runs firewall commands.
type firewallHandoff struct {
	dir  string
	port int
}

type firewallStatus struct {
	State     string              `json:"state"`
	Policy    firewallprov.Policy `json:"policy"`
	Digest    string              `json:"digest"`
	At        time.Time           `json:"at"`
	ExpiresAt *time.Time          `json:"expires_at"`
	Error     string              `json:"error"`
}

type browserFirewallView struct {
	Port       string
	State      string
	StateKey   string
	Rules      []string
	Scope      string
	Networks   string
	Digest     string
	Expires    string
	Trial      bool
	Failed     bool
	ErrorShown string
}

// effective is the state to show: a trial past its expiry is expired, its
// rules are gone.
func (s firewallStatus) effective(now time.Time) string {
	if s.State == "trial" && s.ExpiresAt != nil && !now.Before(*s.ExpiresAt) {
		return "expired"
	}
	return s.State
}

func (h *firewallHandoff) readStatus() (firewallStatus, bool) {
	var st firewallStatus
	f, err := os.OpenFile(filepath.Join(h.dir, firewallStatusName), os.O_RDONLY|oNoFollow, 0)
	if err != nil {
		return st, false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 4<<10 {
		return st, false
	}
	data, err := io.ReadAll(io.LimitReader(f, 4<<10))
	if err != nil || strictjson.Decode(data, &st) != nil {
		return firewallStatus{}, false
	}
	return st, true
}

func (h *firewallHandoff) writeRequest(action string, pol firewallprov.Policy, digest string) error {
	data, err := json.Marshal(map[string]any{"action": action, "policy": pol, "digest": digest})
	if err != nil {
		return err
	}
	tmp := filepath.Join(h.dir, firewallRequestName+".tmp")
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(h.dir, firewallRequestName))
}

// clientInPolicy proves the confirming browser arrived through the new
// rules, so a wrong network cannot be made permanent from the old path.
func clientInPolicy(p firewallprov.Policy, remote string) bool {
	if p.Scope == firewallprov.ScopeAnywhere {
		return true
	}
	ap, err := netip.ParseAddrPort(remote)
	if err != nil {
		return false
	}
	for _, n := range p.Networks {
		if pre, err := netip.ParsePrefix(n); err == nil && pre.Contains(ap.Addr().Unmap()) {
			return true
		}
	}
	return false
}

func parseNetworks(text string) []string {
	out := []string{}
	for _, f := range strings.FieldsFunc(text, func(r rune) bool { return r == ',' || r == ';' || r == ' ' || r == '\n' || r == '\r' || r == '\t' }) {
		out = append(out, f)
	}
	return out
}

func (b *browserUI) firewallPage(w http.ResponseWriter, r *http.Request, c state.VaultCaller, v browserView, fail func(int, string)) {
	if !v.CanManage {
		fail(http.StatusForbidden, "Die Firewall-Einrichtung benötigt Administratorrechte.")
		return
	}
	h := b.firewall
	v.Title = "Firewall"
	v.Section = "firewall"
	view := &browserFirewallView{Scope: firewallprov.ScopeNetworks}
	v.Firewall = view
	if h == nil {
		v.Notice = "Die Firewall-Einrichtung ist auf diesem System nicht eingerichtet."
		b.render(w, http.StatusOK, v)
		return
	}
	view.Port = v.Number(h.port)
	status := http.StatusOK
	post := r.Method == http.MethodPost
	if post {
		if r.URL.Path == "/admin/setup/firewall/confirm" {
			st, ok := h.readStatus()
			if !ok || st.State != "trial" {
				v.Error = "Es läuft kein Test, der bestätigt werden kann."
				status = http.StatusConflict
			} else if !clientInPolicy(st.Policy, r.RemoteAddr) {
				v.Error = "Bestätigen geht nur über einen der neuen Zugänge. Die Konsole in einem neuen Tab über das neue Netz öffnen."
				status = http.StatusConflict
			} else if b.store.RequestSystemChange(r.Context(), c, state.SystemChange{Subject: "firewall-confirm"}) != nil {
				v.Error = systemNotRecorded
				status = http.StatusServiceUnavailable
			} else if err := h.writeRequest("confirm", st.Policy, st.Digest); err != nil {
				v.Error = "Anfrage konnte nicht abgelegt werden."
				status = http.StatusServiceUnavailable
			} else {
				v.Notice = "Bestätigung gesendet. Der Status wird gleich aktualisiert."
			}
		} else {
			view.Scope = r.PostForm.Get("scope")
			view.Networks = r.PostForm.Get("networks")
			pol := firewallprov.Policy{Port: h.port, Scope: view.Scope}
			if view.Scope == firewallprov.ScopeNetworks {
				pol.Networks = parseNetworks(view.Networks)
			}
			plan, err := firewallprov.BuildPlan(pol)
			switch {
			case err != nil:
				v.Error = "Die Angaben sind ungültig. Netze als CIDR eintragen, zum Beispiel 192.168.1.0/24."
				status = http.StatusUnprocessableEntity
			case b.store.RequestSystemChange(r.Context(), c, state.SystemChange{Subject: "firewall-apply"}) != nil:
				v.Error = systemNotRecorded
				status = http.StatusServiceUnavailable
			case h.writeRequest("apply", plan.Policy, plan.Digest) != nil:
				v.Error = "Anfrage konnte nicht abgelegt werden."
				status = http.StatusServiceUnavailable
			default:
				view.Rules, view.Digest = plan.Rules, plan.Digest
				v.Notice = "Test gestartet. Konsole in einem neuen Tab über das neue Netz öffnen und dort bestätigen."
			}
		}
	}
	if st, ok := h.readStatus(); ok {
		view.Digest = st.Digest
		switch st.effective(time.Now()) {
		case "trial":
			view.Trial, view.State, view.StateKey = true, v.Text("Test läuft"), "running"
			if st.ExpiresAt != nil {
				view.Expires = v.Date(*st.ExpiresAt)
			}
		case "expired":
			view.State, view.StateKey = v.Text("Test abgelaufen"), "failed"
		case "confirmed":
			view.State, view.StateKey = v.Text("Dauerhaft aktiv"), "succeeded"
		default:
			view.Failed, view.State, view.StateKey = true, v.Text("Fehlgeschlagen"), "failed"
			if st.Error != "" {
				view.ErrorShown = v.Text("Der Helfer meldete einen Fehler.")
			}
		}
		if len(st.Policy.Networks) > 0 {
			view.Scope = firewallprov.ScopeNetworks
			if view.Networks == "" {
				view.Networks = strings.Join(st.Policy.Networks, "\n")
			}
		} else if st.Policy.Scope == firewallprov.ScopeAnywhere && !post {
			view.Scope = firewallprov.ScopeAnywhere
		}
		if eff := st.effective(time.Now()); eff == "trial" || eff == "confirmed" {
			if plan, err := firewallprov.BuildPlan(st.Policy); err == nil {
				view.Rules = plan.Rules
			}
		}
	} else {
		view.State, view.StateKey = v.Text("Nicht eingerichtet"), ""
	}
	b.render(w, status, v)
}

var errFirewallConfig = errors.New("invalid firewall spool directory")

func newFirewallHandoff(dir string, port int) (*firewallHandoff, error) {
	info, err := os.Lstat(dir)
	if err != nil || !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || !info.IsDir() || info.Mode().Perm()&0o077 != 0 || port < 1024 {
		return nil, errFirewallConfig
	}
	return &firewallHandoff{dir: dir, port: port}, nil
}
